package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/process"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type mcpCommandProfile struct {
	Executable string   `json:"executable,omitempty"`
	Arguments  []string `json:"arguments"`
}

var mcpProfileName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func resolveMCPCommandProfiles(profiles map[string]mcpCommandProfile) (map[string]mcpCommandProfile, error) {
	if len(profiles) == 0 || len(profiles) > 64 {
		return nil, errors.New("configure between one and 64 command profiles")
	}

	currentExecutable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	resolved := make(map[string]mcpCommandProfile, len(profiles))
	for name, profile := range profiles {
		if !mcpProfileName.MatchString(name) || len(profile.Arguments) == 0 || len(profile.Arguments) > 64 {
			return nil, errors.New("invalid profile name or argument count")
		}
		executable := profile.Executable
		if executable == "" {
			executable = currentExecutable
		}
		if !filepath.IsAbs(executable) {
			return nil, errors.New("profile executable paths must be absolute")
		}
		if executable == currentExecutable && len(profile.Arguments) > 1 &&
			profile.Arguments[0] == "mcp" && profile.Arguments[1] == "serve" {
			return nil, errors.New("a command profile cannot start another MCP listener")
		}
		profile.Executable = executable
		resolved[name] = profile
	}
	return resolved, nil
}

type mcpCommandProfileReference struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

func commandProfileDigest(profile mcpCommandProfile) string {
	data, _ := json.Marshal(profile)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func registerMCPCommandProfiles(registry workflowapi.Capabilities, monitor *remote.LocalWorkflowMonitor, profiles map[string]mcpCommandProfile) error {
	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	sort.Strings(names)

	if err := workflowapi.Register(registry, "dockpipe.cli.list", "List administrator-configured Dockpipe CLI and host command profiles.",
		func(_ context.Context, _ mcpNoArguments) ([]string, error) { return names, nil }); err != nil {
		return err
	}

	if err := workflowapi.Register(registry, "dockpipe.cli.profile.start", "Queue a configured command profile and return its retained Dockpipe job ID.",
		func(ctx context.Context, input api.StartCommandProfileRequest) (contract.Job, error) {
			if input.IdempotencyKey == "" || len(input.IdempotencyKey) > 128 {
				return contract.Job{}, &api.APIError{Status: http.StatusBadRequest, Message: "a bounded idempotency key is required"}
			}
			key := sha256.Sum256([]byte(input.IdempotencyKey))
			id := "profile-" + hex.EncodeToString(key[:16])
			ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			return startMCPCommandProfile(ctx, monitor, profiles, input.Profile, id)
		}); err != nil {
		return err
	}

	return workflowapi.Register(registry, "dockpipe.cli.invoke", "Invoke an exact administrator-configured command profile.",
		func(ctx context.Context, input api.CommandProfileRequest) (mcpCommandResult, error) {
			id, err := infrastructure.NewWorkflowRunID()
			if err != nil {
				return mcpCommandResult{}, err
			}
			ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			job, err := startMCPCommandProfile(ctx, monitor, profiles, input.Profile, id)
			if err != nil {
				return mcpCommandResult{}, err
			}
			return waitMCPCommandProfile(ctx, monitor.Client, job)
		})
}

func startMCPCommandProfile(ctx context.Context, monitor *remote.LocalWorkflowMonitor, profiles map[string]mcpCommandProfile, name, id string) (contract.Job, error) {
	profile, ok := profiles[name]
	if !ok {
		return contract.Job{}, deniedMCPAction()
	}
	reference, err := json.Marshal(mcpCommandProfileReference{Name: name, Digest: commandProfileDigest(profile)})
	if err != nil {
		return contract.Job{}, err
	}
	carrier := []byte("name: mcp-command-profile\nsteps:\n  - kind: host\n    cmd: 'exit 1'\n")
	bundle := contract.Bundle{WorkflowFile: localProfileWorkflow, Files: []contract.BundleFile{
		{Path: localProfileWorkflow, Data: carrier}, {Path: localProfileReference, Data: reference},
	}}
	request, err := authorizeEmbeddedMCPBundle(monitor, bundle, id)
	if err != nil {
		return contract.Job{}, err
	}
	job, err := submitMonitoredMCPJob(ctx, monitor.Client, request)
	if errors.Is(err, errUnconfirmedMCPSubmission) {
		return contract.Job{}, commandProfileStatusError(id, "command profile submission is unconfirmed")
	}
	return job, err
}

func waitMCPCommandProfile(parent context.Context, client *remote.Client, job contract.Job) (mcpCommandResult, error) {
	// Return a resumable response before the adapter's request budget expires.
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	ref := mcpRemoteJobRef{ID: job.ID}
	submission := job.Submission
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if job.Submission != submission {
			return mcpCommandResult{}, commandProfileStatusError(ref.ID, "command profile identity could not be confirmed")
		}
		if run, done := monitoredMCPResult(job); done {
			if run.ExitCode == nil || run.Status != "succeeded" && run.Status != "failed" {
				return mcpCommandResult{}, commandProfileStatusError(ref.ID, "command profile ended without an exit code")
			}
			return mcpCommandResult{RunID: ref.ID, ExitCode: *run.ExitCode, Output: run.Output, Truncated: run.Truncated}, nil
		}
		select {
		case <-ctx.Done():
			return mcpCommandResult{}, commandProfileStatusError(ref.ID, "command profile completion is unconfirmed")
		case <-ticker.C:
			observed, err := readMCPRemoteJob(ctx, client, "/v1/job", ref)
			if err == nil {
				job = observed
			}
		}
	}
}

func commandProfileStatusError(id, message string) *api.APIError {
	return &api.APIError{
		Status:  http.StatusServiceUnavailable,
		Message: message + "; inspect the DockPipe job by run ID " + id,
		RunID:   id,
	}
}

type mcpCommandResult = api.CommandProfileResult

func runMCPCommandProfile(ctx context.Context, workspace string, profile mcpCommandProfile, liveLog io.Writer) (mcpCommandResult, error) {
	environment, err := mcpHostEnvironment()
	if err != nil {
		return mcpCommandResult{}, err
	}

	command := exec.CommandContext(ctx, profile.Executable, profile.Arguments...)
	command.Dir = workspace
	command.Env = append(command.Env, "GIT_TERMINAL_PROMPT=0")
	for key, value := range environment {
		command.Env = append(command.Env, key+"="+value)
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "LANG", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "DOCKPIPE_GLOBAL_ROOT", "DOCKPIPE_SYSTEM_ROOT", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(key); ok && !strings.ContainsRune(value, '\x00') {
			command.Env = append(command.Env, key+"="+value)
		}
	}
	command.WaitDelay = time.Second

	var output workflowOutput
	combined := io.MultiWriter(&output, liveLog)
	command.Stdout, command.Stderr = combined, combined
	err = process.RunOwnerBoundWithScope(ctx, command)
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

func executeMonitoredMCPCommand(ctx context.Context, workspace string, profile mcpCommandProfile, output io.Writer) api.Run {
	result, err := runMCPCommandProfile(ctx, workspace, profile, output)
	run := api.Run{Status: "failed", Output: result.Output, Truncated: result.Truncated}

	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		run.Status = "cancelled"
		run.FailureReason = "run context cancelled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		run.FailureReason = "run deadline exceeded"
	case err != nil:
		run.FailureReason = "could not run the approved Dockpipe command"
	default:
		run.ExitCode = &result.ExitCode
		if result.ExitCode == 0 {
			run.Status = "succeeded"
		} else {
			run.FailureReason = "Dockpipe command reported a nonzero exit code"
		}
	}
	return run
}

func workflowCommandHelp() api.CommandHelp {
	var help api.CommandHelp
	for _, section := range mainUsageSections {
		if section.title == "" {
			continue
		}
		item := api.CommandHelpSection{
			Title: section.title,
			Intro: append([]string(nil), section.intro...),
		}
		for _, entry := range section.entries {
			item.Entries = append(item.Entries, api.CommandHelpEntry{Usage: entry.left, Description: entry.right})
		}
		help.Sections = append(help.Sections, item)
	}
	return help
}
