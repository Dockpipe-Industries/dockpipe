package remotecmd

import (
	"bytes"
	"context"
	"encoding/json"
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
)

var disabledLaunchAgentLine = regexp.MustCompile(`^"([^"]+)"\s*=>\s*(disabled|enabled|true|false)\s*[,;]?$`)

func launchAgentDomain() string {
	return "gui/" + strconv.Itoa(os.Getuid())
}

func disabledLaunchAgents(ctx context.Context) (map[string]bool, error) {
	output, err := readLaunchAgentCommand(ctx, "launchctl", "print-disabled", launchAgentDomain())
	if err != nil {
		return nil, fmt.Errorf("check disabled macOS services in the signed-in desktop session: %w", err)
	}
	disabled := make(map[string]bool)
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		fields := disabledLaunchAgentLine.FindStringSubmatch(line)
		if fields != nil {
			disabled[fields[1]] = fields[2] == "disabled" || fields[2] == "true"
		} else if strings.Contains(line, "com.dockpipe.remote.") {
			return nil, errors.New("could not interpret launchctl print-disabled for Dockpipe services")
		}
	}
	return disabled, nil
}

func requireEnabledLaunchAgent(ctx context.Context, name string) error {
	disabled, err := disabledLaunchAgents(ctx)
	if err != nil {
		return err
	}
	if disabled[name] {
		return fmt.Errorf("macOS has disabled %s. Choose Enable service in Connection settings before starting it", name)
	}
	return nil
}

type launchAgentPlist struct {
	Label            string
	ProgramArguments []string
}

// Let the platform parse XML or binary plists. Only use data from the exact
// bounded file snapshot we read, never a command from the registration.
func readLaunchAgentIdentity(ctx context.Context, name string, content []byte) (string, string, error) {
	command := exec.CommandContext(ctx, "plutil", "-convert", "json", "-o", "-", "-")
	command.Stdin = bytes.NewReader(content)
	command.WaitDelay = 2 * time.Second
	data, err := command.Output()
	if err != nil {
		return "", "", fmt.Errorf("read LaunchAgent plist: %w", err)
	}

	var plist launchAgentPlist
	if err := json.Unmarshal(data, &plist); err != nil {
		return "", "", err
	}
	args := plist.ProgramArguments
	if plist.Label != name || len(args) != 5 || !filepath.IsAbs(args[0]) || args[1] != "remote" || args[3] != "--state" || !filepath.IsAbs(args[4]) {
		return "", "", errors.New("unexpected LaunchAgent label or invocation")
	}
	role := args[2]
	if role == "serve" {
		role = "broker"
	} else if role != "worker" {
		return "", "", errors.New("unexpected LaunchAgent role")
	}
	if name != remoteServiceName(args[4], role) {
		return "", "", errors.New("registration name does not match its role and state directory")
	}
	return role, args[4], nil
}

func matchesLaunchAgentRegistration(ctx context.Context, definition serviceDefinition, content []byte) bool {
	role, root, err := readLaunchAgentIdentity(ctx, definition.name, content)
	return err == nil && role == definition.role && len(definition.args) == 5 && root == definition.args[4]
}

func launchAgentHealth(loaded string) (string, string) {
	fields := loadedWorkerLaunchAgentFields(loaded)
	if fields["state"] == "running" || fields["pid"] != "" {
		return "running", ""
	}
	exit, err := strconv.Atoi(fields["last exit code"])
	if err == nil && exit != 0 {
		runs, _ := strconv.Atoi(fields["runs"])
		detail := fmt.Sprintf("Last exit code %d after %d launches.", exit, runs)
		retrying := fields["state"] == "spawn scheduled" || fields["state"] == "waiting" || fields["state"] == "throttled"
		if runs >= 3 && (retrying || strings.Contains(fields["properties"], "keepalive")) {
			return "crash-loop", detail + " Repeated restarts suspected. Check this service's log."
		}
		return "failed", detail
	}
	if fields["state"] == "" {
		return "unknown", "Could not read the launchd job state."
	}
	return "stopped", ""
}

func discoverLaunchAgents(ctx context.Context) ([]serviceRegistration, []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, []string{err.Error()}
	}
	installation := &serviceInstallation{}
	return inspectLaunchAgents(ctx, filepath.Join(home, "Library", "LaunchAgents"), func(ctx context.Context, root, role string) (serviceDefinition, error) {
		return prepareServiceWithInstallation(ctx, root, role, installation)
	})
}

func inspectLaunchAgents(ctx context.Context, directory string, prepare func(context.Context, string, string) (serviceDefinition, error)) ([]serviceRegistration, []string) {
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, []string{err.Error()}
	}
	var services []serviceRegistration
	var warnings []string
	disabled, disabledErr := disabledLaunchAgents(ctx)
	if disabledErr != nil {
		warnings = append(warnings, disabledErr.Error())
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		name, ok := strings.CutSuffix(entry.Name(), ".plist")
		if !ok || !strings.HasPrefix(name, "com.dockpipe.remote.") {
			continue
		}

		path := filepath.Join(directory, entry.Name())
		content, err := readServiceDefinition(path)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		role, root, err := readLaunchAgentIdentity(ctx, name, content)
		if err != nil {
			warnings = append(warnings, name+": "+err.Error())
			continue
		}

		item := serviceRegistration{Name: name, Role: role, StateDirectory: root, Manager: "launchd", Status: "unknown", State: "unavailable"}
		if disabled[name] {
			item.Status = "disabled"
		}
		definition, err := prepare(ctx, root, role)
		if err != nil || definition.path != path {
			item.Detail = "Unable to verify this installation."
			services = append(services, item)
			continue
		}

		item.State = registrationState(root, definition)
		item.CanRemove = true
		if disabled[name] {
			_, item.CanEnable = refreshWorkerServiceDefinition(string(content), definition.content)
			if item.CanEnable {
				_, err := inspectEnableTarget(ctx, definition)
				item.CanEnable = err == nil
			}
			if !item.CanEnable {
				item.Detail = "Review the custom or older registration before enabling it."
			}
		} else if disabledErr == nil {
			loaded, err := readLaunchAgentCommand(ctx, "launchctl", "print", launchAgentDomain()+"/"+name)
			switch {
			case launchctlExitCode(err, launchctlJobNotFound):
				item.Status = "stopped"
			case err != nil:
				item.Detail = err.Error()
			case loadedWorkerLaunchAgentFields(string(loaded))["path"] != path:
				item.Detail = "The loaded job uses a different definition."
				item.CanRemove = false
			default:
				item.Status, item.Detail = launchAgentHealth(string(loaded))
			}
		}
		services = append(services, item)
	}
	return services, warnings
}

// A replaced plist does not change the invocation cached by launchd.
func inspectEnableTarget(ctx context.Context, definition serviceDefinition) (bool, error) {
	output, err := readLaunchAgentCommand(ctx, "launchctl", "print", launchAgentDomain()+"/"+definition.name)
	if launchctlExitCode(err, launchctlJobNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !matchesLaunchInvocation(definition, string(output)) {
		return false, errors.New("the loaded job uses a different definition or invocation")
	}
	return true, nil
}

func matchesLaunchInvocation(definition serviceDefinition, output string) bool {
	fields := loadedWorkerLaunchAgentFields(output)
	if len(definition.args) != 5 || fields["path"] != definition.path || fields["program"] != definition.args[0] {
		return false
	}
	var arguments []string
	for _, block := range loadedLaunchAgentBlocks.FindAllStringSubmatch(output, -1) {
		if block[1] == "arguments" {
			for _, line := range strings.Split(strings.TrimSuffix(block[2], "\n"), "\n") {
				argument, ok := strings.CutPrefix(line, "\t\t")
				if !ok {
					return false
				}
				arguments = append(arguments, argument)
			}
		}
	}
	return slices.Equal(arguments, definition.args)
}

func restoreDisabledLaunchAgent(ctx context.Context, definition serviceDefinition, previous []byte) error {
	target := launchAgentDomain() + "/" + definition.name
	output, err := readLaunchAgentCommand(ctx, "launchctl", "print", target)
	if err == nil {
		fields := loadedWorkerLaunchAgentFields(string(output))
		if !matchesLaunchInvocation(definition, string(output)) || fields["pid"] != "" || fields["state"] != "not running" {
			return errors.New("cannot confirm the original job is stopped; leaving launchd unchanged")
		}
	} else if !launchctlExitCode(err, launchctlJobNotFound) {
		return err
	}

	current, err := readServiceDefinition(definition.path)
	if err != nil || !bytes.Equal(current, previous) {
		return errors.New("registration changed during startup")
	}
	_, err = readLaunchAgentCommand(ctx, "launchctl", "disable", target)
	return err
}

func enableLaunchAgent(ctx context.Context, definition serviceDefinition) error {
	content, err := readServiceDefinition(definition.path)
	if err != nil {
		return err
	}
	refreshed, managed := refreshWorkerServiceDefinition(string(content), definition.content)
	if !managed {
		return errors.New("review the custom LaunchAgent or different installation path before enabling")
	}
	disabled, err := disabledLaunchAgents(ctx)
	if err != nil {
		return err
	}
	if !disabled[definition.name] {
		return errors.New("this service is no longer disabled. Refresh Connection settings")
	}

	target := launchAgentDomain() + "/" + definition.name
	loaded, err := inspectEnableTarget(ctx, definition)
	if err != nil {
		return err
	}
	if _, err := readLaunchAgentCommand(ctx, "plutil", "-lint", definition.path); err != nil {
		return err
	}
	current, err := readServiceDefinition(definition.path)
	if err != nil || !bytes.Equal(current, content) {
		return errors.New("the LaunchAgent changed before enablement. Refresh Connection settings")
	}
	if _, err := readLaunchAgentCommand(ctx, "launchctl", "enable", target); err != nil {
		return err
	}

	if loaded {
		_, err = readLaunchAgentCommand(ctx, "launchctl", "kickstart", target)
	} else {
		err = activateLaunchAgent(ctx, definition, installServiceOnly, false)
	}
	if err != nil {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return errors.Join(fmt.Errorf("service startup failed. Refresh Connection settings: %w", err), restoreDisabledLaunchAgent(recovery, definition, content))
	}
	// A fresh bootstrap used the installed executable. Finish any interrupted
	// update only after launchd accepts it. An existing process needs review.
	if !loaded && len(definition.args) == 5 {
		definition.content = refreshed
		if err := publishServiceDefinitionAgainst(ctx, definition, content, true); err != nil {
			return err
		}
		pending := filepath.Join(definition.args[4], definition.role+"-service-update.json")
		if err := os.Remove(pending); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
