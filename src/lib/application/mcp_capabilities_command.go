package application

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure/process"
)

type mcpCommandProfile struct {
	Executable string   `json:"executable,omitempty"`
	Arguments  []string `json:"arguments"`
}

var mcpProfileName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func registerMCPCommandProfiles(registry workflowapi.Capabilities, workspace string, profiles map[string]mcpCommandProfile) error {
	if len(profiles) == 0 || len(profiles) > 64 {
		return errors.New("configure between one and 64 command profiles")
	}

	currentExecutable, err := os.Executable()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(profiles))
	for name, profile := range profiles {
		if !mcpProfileName.MatchString(name) || len(profile.Arguments) == 0 || len(profile.Arguments) > 64 {
			return errors.New("invalid profile name or argument count")
		}
		executable := profile.Executable
		if executable == "" {
			executable = currentExecutable
		}
		if !filepath.IsAbs(executable) {
			return errors.New("profile executable paths must be absolute")
		}
		if executable == currentExecutable && len(profile.Arguments) > 1 &&
			profile.Arguments[0] == "mcp" && profile.Arguments[1] == "serve" {
			return errors.New("a command profile cannot start another MCP listener")
		}
		profile.Executable = executable
		profiles[name] = profile
		names = append(names, name)
	}
	sort.Strings(names)

	if err := workflowapi.Register(registry, "dockpipe.cli.list", "List administrator-configured Dockpipe CLI and host command profiles.",
		func(_ context.Context, _ mcpNoArguments) ([]string, error) { return names, nil }); err != nil {
		return err
	}

	return workflowapi.Register(registry, "dockpipe.cli.invoke", "Invoke an exact administrator-configured command profile.",
		func(ctx context.Context, input struct {
			Profile string `json:"profile"`
		}) (mcpCommandResult, error) {
			profile, ok := profiles[input.Profile]
			if !ok {
				return mcpCommandResult{}, deniedMCPAction()
			}

			return runMCPCommandProfile(ctx, workspace, profile)
		})
}

type mcpCommandResult struct {
	ExitCode  int    `json:"exit_code"`
	Output    string `json:"output"`
	Truncated bool   `json:"truncated"`
}

func runMCPCommandProfile(ctx context.Context, workspace string, profile mcpCommandProfile) (mcpCommandResult, error) {
	command := exec.CommandContext(ctx, profile.Executable, profile.Arguments...)
	command.Dir = workspace
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "GIT_TERMINAL_PROMPT=0"}
	for _, key := range []string{"HOME", "LANG", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(key); ok && !strings.ContainsRune(value, '\x00') {
			command.Env = append(command.Env, key+"="+value)
		}
	}
	command.WaitDelay = time.Second

	var output workflowOutput
	command.Stdout, command.Stderr = &output, &output
	err := process.RunOwnerBoundWithScope(ctx, command)
	if ctx.Err() != nil {
		return mcpCommandResult{}, ctx.Err()
	}

	result := mcpCommandResult{Output: string(output.data), Truncated: output.truncated}
	if err == nil {
		return result, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		return result, nil
	}
	return mcpCommandResult{}, err
}
