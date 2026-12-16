package remotecmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"dockpipe/src/lib/infrastructure/osauth"
	"dockpipe/src/lib/infrastructure/packageplatform"
	"dockpipe/src/lib/infrastructure/process"
)

// The definition binds a service to both its executable path and installed bytes.
// An application upgrade must not leave a background process silently unreviewed.
type serviceDefinition struct {
	role    string
	name    string
	path    string
	content string
	flatpak bool
	manager string
	args    []string
}

type serviceInfo struct {
	State   string `json:"state"`
	Manager string `json:"manager,omitempty"`
	Pending bool   `json:"pending,omitempty"`
	Status  string `json:"status,omitempty"`
}

func prepareService(ctx context.Context, root, role string) (serviceDefinition, error) {
	return prepareServiceWithInstallation(ctx, root, role, &serviceInstallation{})
}

// Shared only by a single inventory call. Each profile retains its own
// arguments, paths and launchd label.
type serviceInstallation struct {
	fingerprint      string
	bundleIdentifier string
	bundleResolved   bool
}

func prepareServiceWithInstallation(ctx context.Context, root, role string, installation *serviceInstallation) (serviceDefinition, error) {
	command := "serve"
	if role == "worker" {
		command = "worker"
	} else if role != "broker" {
		return serviceDefinition{}, errors.New("service role must be broker or worker")
	}
	executable, err := process.Executable()
	if err != nil {
		return serviceDefinition{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return serviceDefinition{}, err
	}
	name := remoteServiceName(root, role)
	arguments := []string{executable, "remote", command, "--state", root}
	flatpak := packageplatform.IsFlatpak()
	if flatpak {
		applicationID, err := packageplatform.ApplicationID()
		if err != nil {
			return serviceDefinition{}, err
		}
		arguments = flatpakServiceArguments(applicationID, command, root)
	}
	if installation.fingerprint == "" {
		installation.fingerprint, err = executableFingerprint(executable)
		if err != nil {
			return serviceDefinition{}, err
		}
	}
	fingerprint := installation.fingerprint

	var path, content, manager string
	switch runtime.GOOS {
	case "darwin":
		path = filepath.Join(home, "Library", "LaunchAgents", name+".plist")
		if !installation.bundleResolved {
			installation.bundleIdentifier, err = serviceBundleIdentifier(ctx, executable)
			if err != nil {
				return serviceDefinition{}, err
			}
			installation.bundleResolved = true
		}
		bundleIdentifier := installation.bundleIdentifier
		content = launchAgent(name, arguments, filepath.Join(root, role+".log"), bundleIdentifier)
		content = strings.Replace(content, "<plist version=", "<!-- Dockpipe executable sha256: "+fingerprint+" -->\n<plist version=", 1)
	case "linux":
		base := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(base) {
			base = filepath.Join(home, ".config")
		}
		if role == "worker" && !systemdWorkerAvailable(ctx, flatpak) {
			if openRCWorkerAvailable(ctx, flatpak, base) {
				path, content = openRCWorkerDefinition(base, name, arguments, fingerprint)
				manager = "openrc"
			} else {
				path, content, arguments, err = desktopWorkerDefinition(base, home, root, name, arguments, fingerprint, flatpak)
				if err != nil {
					return serviceDefinition{}, err
				}
				manager = "xdg-autostart"
			}
			break
		}
		path = filepath.Join(base, "systemd", "user", name+".service")
		content = systemdUnit(arguments)
		if flatpak {
			// /app and the sandbox PATH do not exist in the host user manager.
			content = systemdUnitWithPath(arguments, "")
		}
		content = "# Dockpipe executable sha256: " + fingerprint + "\n" + content
	case "windows":
		if role == "broker" {
			platform, err := osauth.New()
			if err != nil {
				return serviceDefinition{}, err
			}
			if _, err := platform.SecurityDirectory(); err != nil {
				return serviceDefinition{}, err
			}
		}

		backgroundHost := filepath.Join(filepath.Dir(executable), "dockpipe-worker.exe")
		hostFingerprint, err := executableFingerprint(backgroundHost)
		if err != nil {
			return serviceDefinition{}, fmt.Errorf("the Windows background service executable is unavailable; install the complete Dockpipe package: %w", err)
		}

		fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(fingerprint+hostFingerprint)))
		arguments = []string{backgroundHost, "--cli", executable, "--state", root}
		if role == "broker" {
			arguments = append(arguments, "--role", "broker")
		}

		content, err = prepareWindowsServiceTask(ctx, name, arguments, fingerprint)
		if err != nil {
			return serviceDefinition{}, err
		}
		manager = "task-scheduler"
	default:
		return serviceDefinition{}, errors.New("remote worker services currently support Windows, Linux and macOS")
	}

	return serviceDefinition{role: role, name: name, path: path, content: content, flatpak: flatpak, manager: manager, args: arguments}, nil
}

func remoteServiceName(root, role string) string {
	digest := sha256.Sum256([]byte(root))
	return fmt.Sprintf("com.dockpipe.remote.%s.%x", role, digest[:6])
}

func executableFingerprint(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("service executable must be a regular file")
	}
	hash := sha256.New()
	if _, err := io.CopyN(hash, file, info.Size()); err != nil {
		return "", err
	}
	after, err := file.Stat()
	if err != nil {
		return "", err
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return "", errors.New("service executable changed during inspection; retry")
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func describeService(root, role string) *serviceInfo {
	if role == "worker" {
		boot, err := describeBootWorkerService(root)
		if err != nil {
			return &serviceInfo{State: "unavailable"}
		}
		if boot != nil {
			return boot
		}
	}

	definition, err := prepareService(context.Background(), root, role)
	if err != nil {
		return &serviceInfo{State: "unavailable"}
	}
	manager := definition.manager
	if runtime.GOOS == "darwin" {
		manager = "launchd"
	} else if runtime.GOOS == "linux" && manager == "" {
		manager = "systemd"
	}
	_, pendingErr := os.Lstat(filepath.Join(root, role+"-service-update.json"))
	return &serviceInfo{State: registrationState(root, definition), Manager: manager, Pending: pendingErr == nil}
}

func inspectServiceDefinition(root string, definition serviceDefinition) *serviceInfo {
	if definition.manager == "task-scheduler" {
		exists, matches, err := readWindowsServiceTask(context.Background(), definition.name, definition.content)
		switch {
		case err != nil:
			return &serviceInfo{State: "unavailable"}
		case !exists:
			return &serviceInfo{State: "missing"}
		case !matches:
			return &serviceInfo{State: "update-required"}
		default:
			return &serviceInfo{State: "current"}
		}
	}

	content, err := readServiceDefinition(definition.path)
	if os.IsNotExist(err) {
		return &serviceInfo{State: "missing"}
	}
	if err != nil {
		return &serviceInfo{State: "unavailable"}
	}
	expected := definition.content
	if definition.role == "worker" {
		refreshed, managed := refreshWorkerServiceDefinition(string(content), expected)
		if managed {
			expected = refreshed
			if runtime.GOOS == "linux" && definition.manager == "" {
				current, recorded, err := systemdWorkerActivationMatches(root, content, expected)
				if err != nil || (recorded && !current) {
					return &serviceInfo{State: "update-required"}
				}
				if current {
					return &serviceInfo{State: "current"}
				}
			}
		}
	}
	if string(content) != expected {
		return &serviceInfo{State: "update-required"}
	}
	// This describes registration, not process health or remote reachability.
	return &serviceInfo{State: "current"}
}
