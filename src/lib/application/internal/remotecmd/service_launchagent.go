package remotecmd

import (
	"context"
	"encoding/xml"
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

const launchctlJobNotFound = 113

var errLoadedWorkerLaunchAgentMismatch = errors.New("the loaded macOS work service differs from the standard invocation or could not be checked; review it in Connection settings")
var errActiveWorkerAfterInterruptedUpdate = errors.New("the macOS work service is already active after an interrupted update; review its version before restarting it")
var errUnverifiedLaunchAgentDuringRecovery = errors.New("an unverified launchd job is loaded under this label; review it before restarting")

// A failed bootstrap may still have registered the replacement definition.
type launchAgentBootstrapError struct{ error }

func (err launchAgentBootstrapError) Unwrap() error {
	return err.error
}

func activateLaunchAgent(ctx context.Context, definition serviceDefinition, mode serviceUpdateMode, pending bool) (result error) {
	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := domain + "/" + definition.name
	read := func(tool string, args ...string) ([]byte, error) {
		command := exec.CommandContext(ctx, tool, args...)
		command.WaitDelay = 2 * time.Second
		output, err := command.Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && len(exit.Stderr) > 0 {
				return nil, fmt.Errorf("%s %s: %w: %s", tool, args[0], err, strings.TrimSpace(string(exit.Stderr)))
			}
			if len(output) > 0 && tool == "plutil" {
				return nil, fmt.Errorf("validate LaunchAgent: %w: %s", err, strings.TrimSpace(string(output)))
			}
			return nil, fmt.Errorf("%s %s: %w", tool, args[0], err)
		}
		return output, nil
	}
	run := func(tool string, args ...string) error {
		_, err := read(tool, args...)
		return err
	}

	if err := run("launchctl", "print", domain); err != nil {
		return fmt.Errorf("the paired user's macOS desktop session must be signed in: %w", err)
	}
	if err := run("plutil", "-lint", definition.path); err != nil {
		return err
	}

	if loaded, err := read("launchctl", "print", target); err == nil {
		switch mode {
		case installServiceOnly:
			return nil
		case recoverLaunchAgentRegistration:
			return errUnverifiedLaunchAgentDuringRecovery
		case updateStandardWorker:
			fields := loadedWorkerLaunchAgentFields(string(loaded))
			if !matchesLoadedWorkerLaunchAgent(definition, string(loaded), fields) {
				return errLoadedWorkerLaunchAgentMismatch
			}
			var kickstartErr error
			if pending {
				if fields["pid"] != "" || fields["state"] == "running" {
					return errActiveWorkerAfterInterruptedUpdate
				}
				kickstartErr = run("launchctl", "kickstart", target)
			} else {
				kickstartErr = run("launchctl", "kickstart", "-k", target)
			}
			if !launchctlExitCode(kickstartErr, launchctlJobNotFound) {
				return kickstartErr
			}
		case replaceServiceRegistration:
			if err := run("launchctl", "bootout", target); err != nil {
				return err
			}
		}
	} else if !launchctlExitCode(err, launchctlJobNotFound) {
		return err
	}

	defer func() {
		if result != nil {
			result = launchAgentBootstrapError{result}
		}
	}()

	// launchd can report EIO while disposing of an old registration. Keep a
	// short retry for a transient error and one after launchd has time to
	// release the label. Reconcile the job before either retry.
	var activationErr error
	for _, delay := range []time.Duration{500 * time.Millisecond, 5 * time.Second, 0} {
		activationErr = run("launchctl", "bootstrap", domain, definition.path)
		if !launchctlExitCode(activationErr, 5) {
			return activationErr
		}

		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return errors.Join(activationErr, ctx.Err())
			case <-timer.C:
			}
		}
		inspection := run("launchctl", "print", target)
		if inspection == nil {
			return fmt.Errorf("launchd reports a loaded job after the failed bootstrap; its definition could not be confirmed: %w", activationErr)
		}
		if !launchctlExitCode(inspection, launchctlJobNotFound) {
			return errors.Join(activationErr, inspection)
		}
	}
	return activationErr
}

var loadedLaunchAgentFields = regexp.MustCompile(`(?m)^\t([^\t=\n]+?) = ([^\n]*)$`)
var loadedLaunchAgentBlocks = regexp.MustCompile(`(?ms)^\t(arguments|environment|sockets|event triggers|mach services) = \{\n(.*?)^\t\}$`)

func loadedWorkerLaunchAgentFields(loaded string) map[string]string {
	fields := make(map[string]string)
	for _, match := range loadedLaunchAgentFields.FindAllStringSubmatch(loaded, -1) {
		fields[match[1]] = match[2]
	}
	return fields
}

// Compare the loaded invocation as well as the on-disk definition. launchctl's
// diagnostic format is not an API; an unrecognized layout requires review.
func matchesLoadedWorkerLaunchAgent(definition serviceDefinition, loaded string, fields map[string]string) bool {
	if len(definition.args) != 5 {
		return false
	}
	pathKey := launchAgentEnvironment.FindStringSubmatch(definition.content)
	if pathKey == nil {
		return false
	}
	var environmentPath string
	if err := xml.Unmarshal([]byte("<string>"+pathKey[1]+"</string>"), &environmentPath); err != nil {
		return false
	}

	logPath := filepath.Join(definition.args[4], "worker.log")
	if fields["type"] != "LaunchAgent" || fields["path"] != definition.path || fields["program"] != definition.args[0] ||
		fields["stdout path"] != logPath || fields["stderr path"] != logPath || fields["minimum runtime"] != "10" {
		return false
	}
	if fields["working directory"] != "" || fields["root directory"] != "" {
		return false
	}
	if interval := fields["run interval"]; interval != "" && interval != "0" {
		return false
	}

	properties := strings.Split(fields["properties"], " | ")
	for _, required := range []string{"keepalive", "runatload", "inferred program"} {
		if !slices.Contains(properties, required) {
			return false
		}
	}
	for _, property := range properties {
		switch property {
		case "keepalive", "runatload", "inferred program", "managed LWCR", "has LWCR":
		default:
			return false
		}
	}

	blocks := make(map[string][]string)
	for _, match := range loadedLaunchAgentBlocks.FindAllStringSubmatch(loaded, -1) {
		if match[2] == "" {
			continue
		}
		if match[1] != "arguments" && match[1] != "environment" {
			return false
		}
		for _, line := range strings.Split(strings.TrimSuffix(match[2], "\n"), "\n") {
			value, indented := strings.CutPrefix(line, "\t\t")
			if !indented {
				return false
			}
			blocks[match[1]] = append(blocks[match[1]], value)
		}
	}
	if !slices.Equal(blocks["arguments"], definition.args) {
		return false
	}

	pathMatches := false
	for _, value := range blocks["environment"] {
		key, setting, ok := strings.Cut(value, " => ")
		if !ok {
			return false
		}
		switch key {
		case "PATH":
			pathMatches = setting == environmentPath
		case "XPC_SERVICE_NAME", "OSLogRateLimit":
			// These are added by launchd itself.
		default:
			return false
		}
	}
	return pathMatches
}

func launchctlExitCode(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

func recoverLaunchAgent(ctx context.Context, definition serviceDefinition, previous []byte, activationErr error) error {
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()

	replacement := []byte(definition.content)
	definition.content = string(previous)
	if err := publishServiceDefinitionAgainst(recovery, definition, replacement, true); err != nil {
		return errors.Join(activationErr, fmt.Errorf("could not restore the previous LaunchAgent definition: %w", err))
	}
	if errors.Is(activationErr, errLoadedWorkerLaunchAgentMismatch) || errors.Is(activationErr, errActiveWorkerAfterInterruptedUpdate) {
		return fmt.Errorf("previous LaunchAgent definition restored on disk: %w", activationErr)
	}
	var bootstrapErr launchAgentBootstrapError
	mode := installServiceOnly
	if errors.As(activationErr, &bootstrapErr) {
		mode = recoverLaunchAgentRegistration
	}
	if err := activateLaunchAgent(recovery, definition, mode, false); err != nil {
		return errors.Join(activationErr, fmt.Errorf("previous LaunchAgent definition restored on disk: %w", err))
	}
	if mode == recoverLaunchAgentRegistration {
		return fmt.Errorf("previous LaunchAgent definition restored and loaded: %w", activationErr)
	}
	return fmt.Errorf("previous LaunchAgent definition restored and its job is present: %w", activationErr)
}
