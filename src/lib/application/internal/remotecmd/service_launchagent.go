package remotecmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const launchctlJobNotFound = 113

// A failed bootstrap may still have registered the replacement definition.
type launchAgentBootstrapError struct{ error }

func (err launchAgentBootstrapError) Unwrap() error {
	return err.error
}

func activateLaunchAgent(ctx context.Context, name, path string, replace, restartInPlace bool) (result error) {
	domain := "gui/" + strconv.Itoa(os.Getuid())
	target := domain + "/" + name
	run := func(tool string, args ...string) error {
		command := exec.CommandContext(ctx, tool, args...)
		command.WaitDelay = 2 * time.Second
		output, err := command.Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && len(exit.Stderr) > 0 {
				return fmt.Errorf("%s %s: %w: %s", tool, args[0], err, strings.TrimSpace(string(exit.Stderr)))
			}
			if len(output) > 0 && tool == "plutil" {
				return fmt.Errorf("validate LaunchAgent: %w: %s", err, strings.TrimSpace(string(output)))
			}
			return fmt.Errorf("%s %s: %w", tool, args[0], err)
		}
		return nil
	}

	if err := run("launchctl", "print", domain); err != nil {
		return fmt.Errorf("the paired user's macOS desktop session must be signed in: %w", err)
	}
	if err := run("plutil", "-lint", path); err != nil {
		return err
	}

	if err := run("launchctl", "print", target); err == nil {
		if !replace {
			return nil
		}
		if restartInPlace {
			if err := run("launchctl", "kickstart", "-k", target); !launchctlExitCode(err, launchctlJobNotFound) {
				return err
			}
		} else {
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
		activationErr = run("launchctl", "bootstrap", domain, path)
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
	var bootstrapErr launchAgentBootstrapError
	reload := string(replacement) != definition.content && errors.As(activationErr, &bootstrapErr)
	if err := activateLaunchAgent(recovery, definition.name, definition.path, reload, false); err != nil {
		return errors.Join(activationErr, fmt.Errorf("previous LaunchAgent definition restored, but it could not be loaded: %w", err))
	}
	return fmt.Errorf("previous LaunchAgent definition restored and loaded: %w", activationErr)
}
