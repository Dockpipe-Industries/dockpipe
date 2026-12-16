package remotecmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"dockpipe/src/lib/infrastructure/packageplatform"
	"dockpipe/src/lib/infrastructure/process"
	"golang.org/x/sys/unix"
)

type linuxServiceDirectory struct {
	manager string
	path    string
	suffix  string
}

func linuxServiceDirectories() ([]linuxServiceDirectory, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	defaultBase := filepath.Join(home, ".config")
	bases := []string{defaultBase}
	if base := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(base) && filepath.Clean(base) != defaultBase {
		bases = append([]string{filepath.Clean(base)}, bases...)
	}

	var directories []linuxServiceDirectory
	for _, base := range bases {
		directories = append(directories,
			linuxServiceDirectory{"systemd", filepath.Join(base, "systemd", "user"), ".service"},
			linuxServiceDirectory{"openrc", filepath.Join(base, "rc", "init.d"), ""},
			linuxServiceDirectory{"xdg-autostart", filepath.Join(base, "autostart"), ".desktop"},
		)
	}
	return directories, nil
}

type linuxServiceInstallation struct {
	executable  string
	fingerprint string
	flatpakID   string
}

func currentLinuxServiceInstallation() (linuxServiceInstallation, error) {
	var installation linuxServiceInstallation
	executable, err := process.Executable()
	if err != nil {
		return installation, err
	}
	installation.executable = executable
	installation.fingerprint, err = executableFingerprint(executable)
	if err != nil {
		return installation, err
	}
	if packageplatform.IsFlatpak() {
		installation.flatpakID, err = packageplatform.ApplicationID()
	}
	return installation, err
}

func (installation linuxServiceInstallation) definition(path, name, root, role, manager string) (serviceDefinition, error) {
	command := "serve"
	if role == "worker" {
		command = "worker"
	}
	definition := serviceDefinition{name: name, role: role, path: path, manager: manager, flatpak: packageplatform.IsFlatpak()}
	arguments := []string{installation.executable, "remote", command, "--state", root}
	if installation.flatpakID != "" {
		arguments = flatpakServiceArguments(installation.flatpakID, command, root)
	}
	definition.args = arguments
	switch manager {
	case "systemd":
		definition.manager = ""
		content := systemdUnit(arguments)
		if installation.flatpakID != "" {
			content = systemdUnitWithPath(arguments, "")
		}
		definition.content = "# Dockpipe executable sha256: " + installation.fingerprint + "\n" + content
	case "openrc":
		base := filepath.Dir(filepath.Dir(filepath.Dir(path)))
		_, definition.content = openRCWorkerDefinition(base, name, arguments, installation.fingerprint)
	case "xdg-autostart":
		base := filepath.Dir(filepath.Dir(path))
		var err error
		_, definition.content, definition.args, err = desktopWorkerDefinition(base, base, root, name, arguments, installation.fingerprint, installation.flatpakID != "")
		if err != nil {
			return serviceDefinition{}, err
		}
	}
	return definition, nil
}

func prepareLinuxRegistration(ctx context.Context, root, role, manager string) (serviceDefinition, error) {
	if err := ctx.Err(); err != nil {
		return serviceDefinition{}, err
	}
	directories, err := linuxServiceDirectories()
	if err != nil {
		return serviceDefinition{}, err
	}

	name := remoteServiceName(root, role)
	var path, selectedManager string
	for _, directory := range directories {
		if manager != "" && manager != directory.manager {
			continue
		}
		candidate := filepath.Join(directory.path, name+directory.suffix)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return serviceDefinition{}, err
		}
		if path != "" {
			return serviceDefinition{}, errors.New("multiple service registrations match; select a service manager or inspect duplicate files in the native manager")
		}
		path, selectedManager = candidate, directory.manager
	}
	if path == "" {
		return serviceDefinition{}, errors.New("no matching Linux service registration found")
	}
	installation, err := currentLinuxServiceInstallation()
	if err != nil {
		return serviceDefinition{}, err
	}
	return installation.definition(path, name, root, role, selectedManager)
}

var linuxServiceName = regexp.MustCompile(`^com\.dockpipe\.remote\.(broker|worker)\.[0-9a-f]{12}$`)
var systemdServiceCommand = regexp.MustCompile(`(?m)^ExecStart=(.*)$`)
var desktopServiceCommand = regexp.MustCompile(`(?m)^Exec=(.*)$`)

const openRCQuotedWord = `'(?:[^']|'"'"')*'`

var openRCServiceCommand = regexp.MustCompile(`(?m)^        --umask 077 --env ` + openRCQuotedWord +
	` --stdout ` + openRCQuotedWord + ` --stderr ` + openRCQuotedWord + ` -- (.*)$`)
var systemdServiceWord = regexp.MustCompile(`^"(?:[^"\\]|\\.)*"`)
var openRCServiceWord = regexp.MustCompile(`^` + openRCQuotedWord)

func linuxServiceArguments(manager, content string) []string {
	var line, word *regexp.Regexp
	switch manager {
	case "systemd":
		line, word = systemdServiceCommand, systemdServiceWord
	case "xdg-autostart":
		line, word = desktopServiceCommand, systemdServiceWord
	case "openrc":
		line, word = openRCServiceCommand, openRCServiceWord
	}
	if line == nil {
		return nil
	}
	match := line.FindStringSubmatch(content)
	if match == nil {
		return nil
	}
	command := match[1]
	if manager == "xdg-autostart" {
		// The desktop entry escapes backslashes before Exec argument parsing.
		command = strings.ReplaceAll(command, `\\`, `\`)
	}

	var arguments []string
	for command != "" {
		encoded := word.FindString(command)
		if encoded == "" {
			return nil
		}
		var argument string
		switch manager {
		case "systemd":
			var err error
			argument, err = strconv.Unquote(encoded)
			if err != nil {
				return nil
			}
			argument = strings.NewReplacer("%%", "%", "$$", "$").Replace(argument)
		case "openrc":
			argument = strings.ReplaceAll(encoded[1:len(encoded)-1], `'"'"'`, "'")
		case "xdg-autostart":
			argument = strings.NewReplacer(`\"`, `"`, `\\`, `\`, "\\`", "`", `\$`, `$`, `%%`, `%`).Replace(encoded[1 : len(encoded)-1])
		}
		arguments = append(arguments, argument)
		command = command[len(encoded):]
		if command == "" {
			break
		}
		if command[0] != ' ' {
			return nil
		}
		command = strings.TrimLeft(command, " ")
	}
	return arguments
}

func linuxRegistrationRoot(manager, name, role string, arguments []string) string {
	if len(arguments) == 0 || !filepath.IsAbs(arguments[0]) {
		return ""
	}
	command, offset := "serve", 1
	if role == "worker" {
		command = "worker"
	}
	if manager == "xdg-autostart" && role == "worker" {
		command = "service-worker-desktop"
	} else if len(arguments) == 8 && manager == "systemd" && arguments[1] == "run" && arguments[2] == "--command=dockpipe" {
		if arguments[0] != flatpakServiceArguments(arguments[3], command, "")[0] {
			return ""
		}
		offset = 4
	}

	args := arguments[offset:]
	if manager == "xdg-autostart" && len(args) == 8 && args[4] == "--request" && args[6] == "--expected-digest" {
		args = args[:4]
	}
	if len(args) != 4 || !slices.Equal(args[:3], []string{"remote", command, "--state"}) {
		return ""
	}
	root := args[3]
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || remoteServiceName(root, role) != name {
		return ""
	}
	return root
}

func linuxDefinitionManager(definition serviceDefinition) string {
	if definition.manager == "" {
		return "systemd"
	}
	return definition.manager
}

func desktopAutostartContent(content string) (string, bool) {
	const disabled = "\nHidden=true\n"
	return strings.Replace(content, disabled, "\n", 1), strings.Contains(content, disabled)
}

func matchesLinuxRegistration(definition serviceDefinition, previous []byte) bool {
	manager := linuxDefinitionManager(definition)
	arguments := linuxServiceArguments(manager, string(previous))
	root := linuxRegistrationRoot(manager, definition.name, definition.role, arguments)
	if root == "" || root != linuxRegistrationRoot(manager, definition.name, definition.role, definition.args) {
		return false
	}
	fingerprint := workerServiceFingerprint.FindStringSubmatch(string(previous))
	if fingerprint == nil {
		return false
	}
	// Reconstruct the original template with the old executable path. Do not
	// authorize stop or enable from a matching name and command alone.
	installation := linuxServiceInstallation{executable: arguments[0], fingerprint: fingerprint[1]}
	if manager == "systemd" && len(arguments) == 8 {
		installation.flatpakID = arguments[3]
	}
	expected, err := installation.definition(definition.path, definition.name, root, definition.role, manager)
	if err != nil {
		return false
	}
	content := string(previous)
	if manager == "xdg-autostart" {
		content, _ = desktopAutostartContent(content)
	}
	_, managed := refreshWorkerServiceDefinition(content, expected.content)
	return managed
}

func discoverLinuxServices(ctx context.Context) ([]serviceRegistration, []string) {
	directories, err := linuxServiceDirectories()
	if err != nil {
		return nil, []string{err.Error()}
	}
	installation, installationErr := currentLinuxServiceInstallation()
	var registrations []serviceRegistration
	selectors := make(map[[2]string]int)
	var issues []string
	for _, directory := range directories {
		entries, err := os.ReadDir(directory.path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			issues = append(issues, fmt.Sprintf("cannot read %s service registrations: %v", directory.manager, err))
			continue
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return registrations, issues
			}
			name, matchedSuffix := strings.CutSuffix(entry.Name(), directory.suffix)
			if !matchedSuffix {
				continue
			}
			match := linuxServiceName.FindStringSubmatch(name)
			if match == nil {
				continue
			}
			registration := inspectLinuxRegistration(ctx, directory, entry.Name(), name, match[1], installation, installationErr)
			key := [2]string{directory.manager, name}
			if index, duplicate := selectors[key]; duplicate {
				for _, row := range []*serviceRegistration{&registrations[index], &registration} {
					row.CanRemove = false
					row.CanEnable = false
					row.Detail = "Multiple registrations match this service. Review them in the native service manager."
				}
			} else {
				selectors[key] = len(registrations)
			}
			registrations = append(registrations, registration)
		}
	}
	return registrations, issues
}

func inspectLinuxRegistration(ctx context.Context, directory linuxServiceDirectory, entry, name, role string, installation linuxServiceInstallation, installationErr error) serviceRegistration {
	registration := serviceRegistration{Name: name, Role: role, Manager: directory.manager, State: "unavailable", Status: "unknown"}
	path := filepath.Join(directory.path, entry)
	content, err := readServiceDefinition(path)
	if err != nil {
		registration.Detail = "Cannot read the service registration. Inspect it in the native service manager."
		return registration
	}
	arguments := linuxServiceArguments(directory.manager, string(content))
	root := linuxRegistrationRoot(directory.manager, name, role, arguments)
	if root == "" {
		registration.Detail = "Cannot verify the state directory from the service registration. Inspect it in the native service manager."
		return registration
	}
	registration.StateDirectory = root
	if installationErr != nil {
		registration.Detail = "Cannot inspect the current Dockpipe installation."
		return registration
	}
	definition, err := installation.definition(path, name, root, role, directory.manager)
	if err != nil {
		registration.Detail = err.Error()
		return registration
	}
	registration.CanRemove = matchesLinuxRegistration(definition, content)
	if !registration.CanRemove {
		registration.Detail = "Service contains custom settings. Inspect it in the native service manager."
		return registration
	}

	ready := linuxServiceDefinitionReady(root, definition, content)
	registration.State = "update-required"
	if ready {
		registration.State = "current"
	}
	if registration.State == "current" {
		if _, err := os.Lstat(filepath.Join(root, role+"-service-update.json")); err == nil {
			registration.State = "update-required"
		} else if !os.IsNotExist(err) {
			registration.State = "unavailable"
		}
	}

	switch directory.manager {
	case "systemd":
		inspectLinuxSystemdHealth(ctx, definition, &registration)
	case "openrc":
		inspectLinuxOpenRCHealth(ctx, definition, &registration)
	case "xdg-autostart":
		inspectLinuxDesktopHealth(root, content, &registration)
		if registration.CanEnable && !linuxDesktopAutostartIsCurrent(definition.path) {
			registration.CanEnable = false
			registration.Detail = "This autostart entry is outside this session's configuration directory. Review it in the desktop startup settings."
		}
	}
	if registration.CanEnable && !ready {
		registration.CanEnable = false
		registration.Detail = "Automatic startup is disabled and the registration is out of date. Remove the registration and reinstall the service with the same state directory to preserve configuration."
	}
	return registration
}

func linuxServiceDefinitionReady(root string, definition serviceDefinition, previous []byte) bool {
	content := string(previous)
	if definition.manager == "xdg-autostart" {
		content, _ = desktopAutostartContent(content)
	}
	refreshed, managed := refreshWorkerServiceDefinition(content, definition.content)
	if !managed {
		return false
	}
	if definition.manager == "" && definition.role == "worker" {
		matched, recorded, err := systemdWorkerActivationMatches(root, previous, refreshed)
		return err == nil && (matched || !recorded && content == refreshed)
	}
	return content == refreshed
}

func linuxDesktopAutostartIsCurrent(path string) bool {
	directories, err := linuxServiceDirectories()
	if err != nil {
		return false
	}
	for _, directory := range directories {
		if directory.manager == "xdg-autostart" {
			return directory.path == filepath.Dir(path)
		}
	}
	return false
}

func linuxSystemdProperties(ctx context.Context, definition serviceDefinition) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	command := serviceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "show", "--all",
		"--property=FragmentPath,DropInPaths,NeedDaemonReload,UnitFileState,ActiveState,SubState,Result,NRestarts", definition.name+".service")
	output, err := command.Output()
	if err != nil {
		return nil, err
	}
	properties := make(map[string]string)
	for _, line := range strings.Split(string(output), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			properties[key] = value
		}
	}
	return properties, nil
}

func systemdUsesLinuxRegistration(definition serviceDefinition, properties map[string]string) bool {
	loaded, err := os.Stat(properties["FragmentPath"])
	if err != nil {
		return false
	}
	expected, err := os.Stat(definition.path)
	return err == nil && os.SameFile(loaded, expected)
}

func inspectLinuxSystemdHealth(ctx context.Context, definition serviceDefinition, registration *serviceRegistration) {
	properties, err := linuxSystemdProperties(ctx, definition)
	if err != nil {
		registration.Detail = "Cannot query the systemd user manager. Open the service manager from the owning user session."
		registration.CanRemove = false
		return
	}
	if !systemdUsesLinuxRegistration(definition, properties) {
		registration.Detail = "Systemd uses a different service file or the unit is masked. Inspect the unit in the user service manager."
		registration.CanRemove = false
		if properties["UnitFileState"] == "masked" || properties["UnitFileState"] == "masked-runtime" {
			registration.Status = "disabled"
		}
		return
	}
	registration.Status, registration.Detail = linuxSystemdHealth(properties)
	dropIns, inspected := properties["DropInPaths"]
	if !inspected || dropIns != "" || properties["NeedDaemonReload"] != "no" {
		registration.Detail = "Systemd has service overrides or unapplied configuration. Inspect the unit in the user service manager."
		registration.CanRemove = false
		return
	}
	registration.CanEnable = linuxSystemdDisabled(properties)
}

func linuxSystemdDisabled(properties map[string]string) bool {
	state := properties["UnitFileState"]
	return state == "disabled" || state == "linked" || state == "linked-runtime"
}

func linuxSystemdHealth(properties map[string]string) (status, detail string) {
	restarts, _ := strconv.Atoi(properties["NRestarts"])
	failed := properties["Result"] != "" && properties["Result"] != "success"
	if (restarts > 1 && (properties["SubState"] == "auto-restart" || failed)) || properties["Result"] == "start-limit-hit" {
		return "crash-loop", "Systemd reports repeated exits. Inspect the unit journal for the failure."
	}
	if properties["ActiveState"] == "failed" {
		return "failed", "Systemd reports a failed service. Inspect the unit journal for the failure."
	}
	if properties["ActiveState"] == "active" {
		if linuxSystemdDisabled(properties) {
			return "running", "The service is running and its automatic startup is disabled."
		}
		return "running", ""
	}
	if linuxSystemdDisabled(properties) {
		return "disabled", "Automatic startup is disabled. Use Enable service to restore it."
	}
	if properties["ActiveState"] == "inactive" {
		return "stopped", ""
	}
	return "unknown", "Systemd is changing the service state."
}

func inspectLinuxOpenRCHealth(ctx context.Context, definition serviceDefinition, registration *serviceRegistration) {
	base := filepath.Dir(filepath.Dir(filepath.Dir(definition.path)))
	if !openRCWorkerAvailable(ctx, definition.flatpak, base) {
		registration.Detail = "Cannot inspect the OpenRC user service without its initialized user session."
		registration.CanRemove = false
		return
	}
	tool, err := findOpenRCTool("rc-status")
	if err != nil {
		registration.Detail = "OpenRC's rc-status tool is unavailable."
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, tool, "--user", "--nocolor", "--format", "ini", "--all")
	command.Env = append(os.Environ(), "XDG_CONFIG_HOME="+base)
	command.WaitDelay = 2 * time.Second
	output, err := command.Output()
	if err != nil {
		registration.Detail = "Cannot query OpenRC service health from the owning user session."
		return
	}
	registration.Status, registration.Detail = linuxOpenRCHealth(string(output), definition.name)
	if requireEnabledOpenRCWorker(definition) != nil {
		enabled := filepath.Join(base, "rc", "runlevels", "default", definition.name)
		if _, err := os.Lstat(enabled); !os.IsNotExist(err) {
			registration.Detail = "OpenRC reports a different default runlevel entry. Inspect it in the user service manager."
			registration.CanRemove = false
			return
		}
		registration.CanEnable = true
		if registration.Status == "stopped" || registration.Status == "unknown" {
			registration.Status = "disabled"
			registration.Detail = "Automatic startup is disabled. Use Enable service to restore it."
		} else if registration.Status == "running" {
			registration.Detail = "The service is running and its automatic startup is disabled."
		}
	}
}

// rc-status reports the count from the current supervisor respawn period
// in parentheses after the service uptime.
var openRCRestartCount = regexp.MustCompile(`\(([0-9]+)\)$`)

func linuxOpenRCHealth(output, name string) (status, detail string) {
	for _, line := range strings.Split(output, "\n") {
		key, rawValue, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != name {
			continue
		}
		value := strings.TrimSpace(rawValue)
		state, _, _ := strings.Cut(value, " ")
		switch state {
		case "started":
			if match := openRCRestartCount.FindStringSubmatch(value); match != nil {
				count, _ := strconv.Atoi(match[1])
				if count > 2 {
					return "crash-loop", "OpenRC reports repeated exits. Inspect the worker log for the failure."
				}
			}
			return "running", ""
		case "crashed", "failed", "unsupervised":
			return "failed", "OpenRC reports a failed worker. Inspect the worker log for the failure."
		case "stopped", "inactive":
			return "stopped", ""
		}
	}
	return "unknown", "OpenRC did not report a settled state for the service."
}

func inspectLinuxDesktopHealth(root string, content []byte, registration *serviceRegistration) {
	if _, hidden := desktopAutostartContent(string(content)); hidden {
		registration.Status = "disabled"
		registration.Detail = "Desktop autostart is disabled. Use Enable service from the desktop session to restore it."
		registration.CanEnable = requireDesktopWorkerSession() == nil
		return
	}
	lockPath := filepath.Join(root, "worker-desktop-supervisor.lock")
	fd, err := unix.Open(lockPath, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		registration.Status = "stopped"
		return
	}
	if err != nil {
		registration.Detail = "Cannot inspect the desktop worker supervisor lock."
		return
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0o077 != 0 || stat.Nlink != 1 || int64(stat.Uid) != int64(os.Getuid()) {
		registration.Detail = "The desktop worker supervisor lock is invalid."
		return
	}

	err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
	switch {
	case errors.Is(err, unix.EWOULDBLOCK):
		var activeToken [sha256.Size]byte
		count, err := unix.Pread(fd, activeToken[:], 0)
		if err != nil || count != len(activeToken) || activeToken != sha256.Sum256(content) {
			registration.Detail = "The desktop worker supervisor lock belongs to a different registration or is being initialized."
			return
		}
		registration.Status = "running"
		registration.Detail = "The desktop worker supervisor is running. Its worker connection is unverified."
	case err == nil:
		registration.Status = "stopped"
	default:
		registration.Detail = "Cannot inspect the desktop worker supervisor lock."
	}
}

func enableLinuxService(ctx context.Context, definition serviceDefinition) error {
	previous, err := readServiceDefinition(definition.path)
	if err != nil {
		return err
	}
	if definition.manager == "xdg-autostart" {
		_, hidden := desktopAutostartContent(string(previous))
		if !hidden {
			return errors.New("desktop worker autostart is already enabled")
		}
	}
	manager := linuxDefinitionManager(definition)
	root := linuxRegistrationRoot(manager, definition.name, definition.role, definition.args)
	if root == "" || !linuxServiceDefinitionReady(root, definition, previous) {
		return errors.New("service registration differs from the current installation; review and update it before enabling")
	}

	switch definition.manager {
	case "xdg-autostart":
		if !linuxDesktopAutostartIsCurrent(definition.path) {
			return errors.New("desktop startup entry is outside the current session's configuration directory")
		}
		if err := requireDesktopWorkerSession(); err != nil {
			return err
		}
		if err := publishServiceDefinitionAgainst(ctx, definition, previous, true); err != nil {
			return err
		}
		if err := activateDesktopWorker(ctx, definition); err != nil {
			var row serviceRegistration
			inspectLinuxDesktopHealth(root, []byte(definition.content), &row)
			if row.Status != "stopped" {
				return fmt.Errorf("desktop startup unconfirmed; inspect its supervisor: %w", err)
			}
			recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			enabled := []byte(definition.content)
			definition.content = string(previous)
			return errors.Join(err, publishServiceDefinitionAgainst(recovery, definition, enabled, true))
		}
		return nil
	case "openrc":
		base := filepath.Dir(filepath.Dir(filepath.Dir(definition.path)))
		if !openRCWorkerAvailable(ctx, definition.flatpak, base) {
			return errors.New("OpenRC user session is unavailable; enable the service from its owning user session")
		}
		entry := filepath.Join(base, "rc", "runlevels", "default", definition.name)
		if _, err := os.Lstat(entry); !os.IsNotExist(err) {
			return errors.New("cannot confirm OpenRC automatic startup is disabled")
		}
		return changeOpenRCWorker(ctx, definition, enableOpenRCWorker)
	}

	properties, err := linuxSystemdProperties(ctx, definition)
	if err != nil {
		return fmt.Errorf("inspect the systemd user service: %w", err)
	}
	if !linuxSystemdDisabled(properties) {
		return errors.New("systemd service is already enabled, or its startup was blocked by a mask; inspect it in the user service manager")
	}
	dropIns, inspected := properties["DropInPaths"]
	if !inspected || dropIns != "" || properties["NeedDaemonReload"] != "no" || !systemdUsesLinuxRegistration(definition, properties) {
		return errors.New("systemd uses overrides or a different or unapplied service file; review the service in the user service manager")
	}
	current, err := readServiceDefinition(definition.path)
	if err != nil || string(current) != string(previous) {
		return errors.New("service registration changed before enablement; inspect it before retrying")
	}
	err = runServiceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "enable", "--now", definition.name+".service")
	if err == nil {
		return nil
	}

	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	after, probeErr := linuxSystemdProperties(recovery, definition)
	current, readErr := readServiceDefinition(definition.path)
	_, inspected = after["DropInPaths"]
	if probeErr != nil || readErr != nil || !inspected || string(current) != string(previous) ||
		after["UnitFileState"] != "enabled" || (after["ActiveState"] != "inactive" && after["ActiveState"] != "failed") ||
		after["NeedDaemonReload"] != "no" || after["DropInPaths"] != "" || !systemdUsesLinuxRegistration(definition, after) {
		return errors.Join(err, probeErr, readErr)
	}
	return errors.Join(err, runServiceManagerCommand(recovery, definition.flatpak, "systemctl", "--user", "disable", definition.name+".service"))
}
