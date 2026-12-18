package remotecmd

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	remoteio "dockpipe/src/lib/infrastructure/remote"
)

func installService(ctx context.Context, root, role string) error {
	return installServiceWithReplacement(ctx, root, role, false)
}

type serviceUpdateMode uint8

const (
	installServiceOnly serviceUpdateMode = iota
	enableOpenRCWorker
	replaceServiceRegistration
	updateStandardWorker
	recoverStandardOpenRCWorker
	recoverLaunchAgentRegistration
	uninstallService
)

func installServiceWithReplacement(ctx context.Context, root, role string, replace bool) error {
	mode := installServiceOnly
	if replace {
		mode = replaceServiceRegistration
	}
	return installRemoteService(ctx, root, role, mode)
}

func installRemoteService(ctx context.Context, root, role string, mode serviceUpdateMode) error {
	replace := mode != installServiceOnly
	automatic := mode == updateStandardWorker
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if role != "broker" && role != "worker" {
		return errors.New("service role must be broker or worker")
	}
	if role == "broker" {
		if err := requireLocalBroker(root); err != nil {
			return err
		}
	}
	config := "operator.json"
	if role == "worker" {
		config = "worker.json"
	}
	if _, err := os.Stat(filepath.Join(root, config)); err != nil {
		if automatic && os.IsNotExist(err) {
			return nil
		}
		return err
	}
	unlock, err := lockService(root)
	if err != nil {
		return err
	}
	defer unlock()
	if role == "worker" {
		boot, err := describeBootWorkerService(root)
		if err != nil {
			return fmt.Errorf("check the Windows boot worker before changing worker startup: %w", err)
		}
		if boot != nil {
			if automatic {
				return nil
			}
			return errors.New("this pairing is managed by the Windows boot service; use Windows Services or Update-BootWorker.ps1")
		}
	}

	if role == "broker" {
		if err := checkBrokerServiceAddress(ctx, root); err != nil {
			return err
		}
	}

	definition, err := prepareService(ctx, root, role)
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		disabled, err := disabledLaunchAgents(ctx)
		if err != nil {
			return err
		}
		if disabled[definition.name] {
			if automatic {
				return nil
			}
			return fmt.Errorf("macOS has disabled %s. Choose Enable service in Connection settings", definition.name)
		}
	}
	if definition.manager == "xdg-autostart" {
		if err := requireDesktopWorkerSession(); err != nil {
			return err
		}
	}

	pendingPath := filepath.Join(root, role+"-service-update.json")
	_, pendingErr := os.Lstat(pendingPath)
	if pendingErr != nil && !os.IsNotExist(pendingErr) {
		return pendingErr
	}
	if !replace && pendingErr == nil {
		return fmt.Errorf("previous service activation did not finish; retry remote service --role %s --replace", role)
	}

	var previous []byte
	var exists bool
	if definition.manager == "task-scheduler" && !automatic {
		exists, matches, err := readWindowsServiceTask(ctx, definition.name, definition.content)
		if err != nil {
			return err
		}
		if exists && !matches && !replace {
			return fmt.Errorf("%s task %s differs from this Dockpipe installation; review it, then use remote service --role %s --replace",
				role, definition.name, role)
		}
	} else if definition.manager != "task-scheduler" {
		previous, exists, err = readServiceForReplacement(definition, replace)
		if err != nil {
			return err
		}
		if automatic {
			if !exists {
				return nil
			}
			content, managed := refreshWorkerServiceDefinition(string(previous), definition.content)
			if !managed {
				return errors.New("work service has custom settings or uses a different installation path; review it in Connection settings")
			}
			definition.content = content
			if runtime.GOOS == "darwin" {
				if pendingErr != nil && content == string(previous) {
					return nil
				}
				return updateStandardLaunchAgent(ctx, definition, previous, pendingPath, pendingErr == nil)
			}
			if runtime.GOOS == "linux" && definition.manager == "" {
				return updateStandardSystemdWorker(ctx, root, definition, previous, pendingPath, pendingErr == nil)
			}
			if pendingErr != nil && content == string(previous) {
				return nil
			}
			// An XDG incumbent exits as soon as its definition changes. Its
			// pinned executable cannot be relaunched from an overwritten path.
			if definition.manager == "xdg-autostart" {
				return errors.New("XDG desktop autostart requires a manual work service update in Connection settings")
			}
			if definition.manager == "openrc" {
				if err := requireEnabledOpenRCWorker(definition); err != nil {
					return err
				}
			}
		}
	}

	markPending := func() error {
		return remoteio.WritePrivate(pendingPath, map[string]bool{"pending": true})
	}
	if definition.manager == "task-scheduler" && automatic {
		updated, err := updateWindowsWorkerTask(ctx, definition.name, definition.content, pendingErr == nil, markPending)
		if err != nil || !updated {
			return err
		}
	} else {
		if err := markPending(); err != nil {
			return err
		}
		if replace && runtime.GOOS == "linux" && role == "worker" && definition.manager == "" {
			if err := clearSystemdWorkerActivation(root); err != nil {
				return err
			}
		}
		if definition.manager != "task-scheduler" {
			if err := publishServiceDefinitionAgainst(ctx, definition, previous, exists); err != nil {
				return err
			}
		}
		var activationErr error
		if runtime.GOOS == "darwin" {
			activationErr = activateLaunchAgent(ctx, definition, mode, pendingErr == nil)
			if activationErr != nil && exists {
				activationErr = recoverLaunchAgent(ctx, definition, previous, activationErr)
			}
		} else if automatic && definition.manager == "openrc" {
			activationErr = restartEnabledOpenRCWorker(ctx, definition, pendingErr == nil)
		} else {
			activationErr = activateService(ctx, definition, replace)
		}
		if activationErr != nil {
			return fmt.Errorf("service activation failed; pairing is preserved: %w", activationErr)
		}
	}
	if role == "broker" {
		if err := waitForBrokerService(ctx, root); err != nil {
			return err
		}
	}
	return os.Remove(pendingPath)
}

func activateService(ctx context.Context, definition serviceDefinition, replace bool) error {
	switch definition.manager {
	case "task-scheduler":
		return activateWindowsServiceTask(ctx, definition.name, definition.content, replace)
	case "openrc":
		return activateOpenRCWorker(ctx, definition, replace)
	case "xdg-autostart":
		return activateDesktopWorker(ctx, definition)
	}

	return activateServiceForPlatform(ctx, definition, replace, runtime.GOOS)
}

func activateServiceForPlatform(ctx context.Context, definition serviceDefinition, replace bool, platform string) error {
	path, name, flatpak := definition.path, definition.name, definition.flatpak
	run := func(tool string, args ...string) error {
		return runServiceManagerCommand(ctx, flatpak, tool, args...)
	}
	if platform == "darwin" {
		mode := installServiceOnly
		if replace {
			mode = replaceServiceRegistration
		}
		return activateLaunchAgent(ctx, definition, mode, false)
	}
	if flatpak {
		// The unit lives in the app's host-visible XDG config directory. Link it
		// explicitly rather than writing through Flatpak's redirected ~/.config.
		if err := run("systemctl", "--user", "link", path); err != nil {
			return err
		}
	}
	if err := run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if replace {
		if err := run("systemctl", "--user", "enable", name+".service"); err != nil {
			return err
		}
		return run("systemctl", "--user", "restart", name+".service")
	}
	return run("systemctl", "--user", "enable", "--now", name+".service")
}

func serviceManagerCommand(ctx context.Context, flatpak bool, tool string, args ...string) *exec.Cmd {
	if flatpak {
		args = append([]string{"--host", "--watch-bus", tool}, args...)
		tool = "flatpak-spawn"
	}
	command := exec.CommandContext(ctx, tool, args...)
	command.WaitDelay = 2 * time.Second
	return command
}

func runServiceManagerCommand(ctx context.Context, flatpak bool, tool string, args ...string) error {
	command := serviceManagerCommand(ctx, flatpak, tool, args...)
	command.Stdout, command.Stderr = os.Stderr, os.Stderr
	return command.Run()
}

func systemdWorkerAvailable(ctx context.Context, flatpak bool) bool {
	if !flatpak {
		info, err := os.Stat("/run/systemd/system")
		return err == nil && info.IsDir()
	}

	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return exec.CommandContext(probe, "flatpak-spawn", "--host", "test", "-d", "/run/systemd/system").Run() == nil
}

func launchAgent(name string, arguments []string, log string, bundleIdentifier string) string {
	escape := func(value string) string {
		var buffer bytes.Buffer
		_ = xml.EscapeText(&buffer, []byte(value))
		return buffer.String()
	}
	var values strings.Builder
	for _, argument := range arguments {
		fmt.Fprintf(&values, "<string>%s</string>\n", escape(argument))
	}
	association := ""
	if bundleIdentifier != "" {
		association = "<key>AssociatedBundleIdentifiers</key><array><string>" + escape(bundleIdentifier) + "</string></array>\n"
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array>%s</array>
%s<key>EnvironmentVariables</key><dict><key>PATH</key><string>%s</string></dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>10</integer>
<key>Umask</key><integer>63</integer>
<key>StandardOutPath</key><string>%s</string>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, escape(name), values.String(), association, escape(os.Getenv("PATH")), escape(log), escape(log))
}

func systemdUnit(arguments []string) string {
	return systemdUnitWithPath(arguments, os.Getenv("PATH"))
}

func flatpakServiceArguments(applicationID, command, root string) []string {
	return []string{"/usr/bin/flatpak", "run", "--command=dockpipe", applicationID, "remote", command, "--state", root}
}

func systemdUnitWithPath(arguments []string, environmentPath string) string {
	return systemdService(arguments, environmentPath, "")
}

func systemdService(arguments []string, environmentPath, uid string) string {
	quoted := make([]string, len(arguments))
	for index, argument := range arguments {
		argument = strings.ReplaceAll(argument, "%", "%%")
		argument = strings.ReplaceAll(argument, "$", "$$")
		quoted[index] = strconv.Quote(argument)
	}
	environment := ""
	if environmentPath != "" {
		environmentPath = strings.ReplaceAll(environmentPath, "%", "%%")
		environment = "Environment=" + strconv.Quote("PATH="+environmentPath) + "\n"
	}
	target := "default.target"
	var ordering, account string
	if uid != "" {
		ordering = "Wants=network-online.target\n"
		account = "User=" + uid + "\n"
		target = "multi-user.target"
	}
	return fmt.Sprintf(`[Unit]
Description=Dockpipe remote node
%sAfter=network-online.target

[Service]
%sType=simple
ExecStart=%s
%sRestart=on-failure
RestartSec=10
KillMode=control-group
UMask=0077

[Install]
WantedBy=%s
`, ordering, account, strings.Join(quoted, " "), environment, target)
}
