package remote

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/process"
)

type boundedLog struct {
	mutex     sync.Mutex
	data      []byte
	truncated bool
}

func (log *boundedLog) Write(data []byte) (int, error) {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	remaining := contract.MaxLog - len(log.data)
	if len(data) > remaining {
		log.truncated = true
	}
	log.data = append(log.data, data[:min(len(data), remaining)]...)
	return len(data), nil
}

func (log *boundedLog) preview(previousSize int, previousTruncated bool) (contract.LiveLog, bool) {
	log.mutex.Lock()
	defer log.mutex.Unlock()

	size := min(len(log.data), contract.MaxLiveLog)
	truncated := log.truncated || len(log.data) > size
	if size == previousSize && truncated == previousTruncated {
		return contract.LiveLog{}, false
	}

	return contract.LiveLog{Data: append([]byte(nil), log.data[:size]...), Truncated: truncated}, true
}

// Keep the terminal cause visible even when workflow output filled the log.
func (log *boundedLog) appendDiagnostic(message string) {
	log.mutex.Lock()
	defer log.mutex.Unlock()
	diagnostic := []byte("\n" + message + "\n")
	if len(diagnostic) > contract.MaxLog {
		diagnostic = diagnostic[:contract.MaxLog]
	}
	retained := min(len(log.data), contract.MaxLog-len(diagnostic))
	if retained < len(log.data) {
		log.truncated = true
	}
	log.data = append(log.data[:retained], diagnostic...)
}

func ValidateProfiles(profiles map[string]contract.Profile) error {
	if len(profiles) == 0 || len(profiles) > contract.MaxProfiles {
		return errors.New("configure between 1 and 32 local workflow profiles")
	}
	for name, profile := range profiles {
		if !contract.ValidID(name) || !filepath.IsAbs(profile.Workdir) || profile.TimeoutSeconds < 1 || profile.TimeoutSeconds > 86400 || len(profile.Artifacts) > 32 {
			return errors.New("invalid worker profile bounds")
		}
		if profile.App != nil {
			if err := profile.App.Validate(); err != nil {
				return err
			}
		}
		if err := validateProfileEntryPoint(profile); err != nil {
			return err
		}
		if profile.Workflow != "" && (strings.HasPrefix(profile.Workflow, "-") || strings.ContainsAny(profile.Workflow, "\\/:\x00\r\n")) {
			return errors.New("invalid workflow name")
		}
		if profile.WorkflowFile != "" && !filepath.IsAbs(profile.WorkflowFile) {
			return errors.New("workflow_file must be an absolute local path")
		}
		if err := infrastructure.ValidateUnlinkedPath(profile.Workdir); err != nil {
			return errors.New("profile checkout must exist without symlinks")
		}
		info, err := os.Stat(profile.Workdir)
		if err != nil || !info.IsDir() {
			return errors.New("profile checkout must be a directory")
		}
		for _, path := range profile.Artifacts {
			if !SafeRelative(path) {
				return errors.New("profile artifacts must be exact relative file paths")
			}
		}
	}
	return nil
}

func validateProfileEntryPoint(profile contract.Profile) error {
	if profile.CLIArguments == nil {
		if (profile.Workflow == "") == (profile.WorkflowFile == "") {
			return errors.New("profile requires a workflow name, workflow_file, or cli_arguments")
		}
		return nil
	}
	if profile.Workflow != "" || profile.WorkflowFile != "" || len(profile.CLIArguments) == 0 ||
		len(profile.CLIArguments) > 64 || strings.TrimSpace(profile.CLIArguments[0]) == "" {
		return errors.New("CLI profile requires one bounded argument vector")
	}
	var size int
	for _, argument := range profile.CLIArguments {
		size += len(argument)
		if strings.ContainsRune(argument, 0) || len(argument) > 2048 || size > 16<<10 {
			return errors.New("CLI profile argument vector exceeds its bounds")
		}
	}
	return nil
}

// Execute invokes the existing local Dockpipe boundary, with argv fixed by a
// locally approved profile. The broker has no generic remote-shell capability.
func Execute(ctx context.Context, executable string, profile contract.Profile) contract.Result {
	return execute(ctx, executable, profile, &boundedLog{})
}

func execute(ctx context.Context, executable string, profile contract.Profile, log *boundedLog) contract.Result {
	result := contract.Result{Status: "failure", ExitCode: -1, StartedAt: time.Now().UTC(), OS: runtime.GOOS, Architecture: runtime.GOARCH}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(profile.TimeoutSeconds)*time.Second)
	defer cancel()
	command := workerCommand(ctx, executable, workflowArguments(profile), profile)
	command.Stdout = log
	command.Stderr = log
	err := process.RunObserved(command, func(command *exec.Cmd) func(error) {
		metadata := []string{"DOCKPIPE_WORKFLOW_NAME=" + profile.Workflow}
		observation := infrastructure.ObserveExecution("", command, metadata, profile.Workdir, "host", "")
		return func(err error) {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			observation.Finish(command, err)
		}
	})
	if command.ProcessState != nil {
		result.ExitCode = command.ProcessState.ExitCode()
	}
	if ctx.Err() != nil {
		if errors.Is(context.Cause(ctx), context.Canceled) {
			result.Status = "cancelled"
		} else {
			log.appendDiagnostic("Dockpipe workflow stopped: " + context.Cause(ctx).Error())
		}
	} else if err == nil {
		result.Status = "success"
	} else {
		log.appendDiagnostic("Dockpipe workflow process failed.")
	}
	result.Log = string(log.data)
	result.LogTruncated = log.truncated
	result.FinishedAt = time.Now().UTC()
	return completeWorkflowArtifacts(result, profile)
}

func workflowArguments(profile contract.Profile) []string {
	arguments := profile.CLIArguments
	if arguments == nil {
		arguments = []string{"--workdir", profile.Workdir}
		if profile.WorkflowFile != "" {
			arguments = append(arguments, "--workflow-file", profile.WorkflowFile)
		} else {
			arguments = append(arguments, "--workflow", profile.Workflow)
		}
	}
	return arguments
}

func workerCommand(ctx context.Context,
	executable string,
	arguments []string,
	profile contract.Profile) *exec.Cmd {
	command := exec.CommandContext(ctx, executable, arguments...)
	command.Dir = profile.Workdir
	command.Stdin = nil
	// Do not inherit broker or provider credentials from the worker environment.
	names := []string{"PATH", "HOME", "USER", "TMPDIR", "LANG", "LC_ALL", "DOCKPIPE_GLOBAL_ROOT"}
	if runtime.GOOS == "windows" {
		names = append(names, "SystemRoot", "WINDIR", "COMSPEC", "PATHEXT",
			"USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP")
	}
	if profile.App != nil && profile.App.Kind == contract.AppKindDesktop {
		names = append(names, "DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS")
	}

	for _, name := range names {
		if value, exists := os.LookupEnv(name); exists {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	command.Env = append(command.Env, "DOCKPIPE_REMOTE_WORKER=1")
	command.WaitDelay = 2 * time.Second
	return command
}

func completeWorkflowArtifacts(result contract.Result, profile contract.Profile) contract.Result {
	if result.Status != "success" || len(profile.Artifacts) == 0 {
		return result
	}
	artifacts, err := collectArtifacts(profile)
	if err != nil {
		result.Status = "failure"
		result.ExitCode = -1
		result.Log = "Workflow completed, but artifact collection failed: " + err.Error()
		return result
	}
	result.Artifacts = artifacts
	return result
}

func collectArtifacts(profile contract.Profile) (map[string][]byte, error) {
	artifacts := make(map[string][]byte)
	root, err := os.OpenRoot(profile.Workdir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	total := 0
	for _, name := range profile.Artifacts {
		if !SafeRelative(name) {
			return nil, errors.New("invalid artifact path")
		}
		if err := infrastructure.ValidateUnlinkedPath(filepath.Join(profile.Workdir, name)); err != nil {
			return nil, errors.New("artifact is missing or linked")
		}
		before, err := root.Lstat(name)
		if err != nil || !before.Mode().IsRegular() || before.Size() > int64(contract.MaxArtifacts-total) {
			return nil, errors.New("artifact is not a bounded regular file")
		}
		file, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) || info.Size() > int64(contract.MaxArtifacts-total) {
			_ = file.Close()
			return nil, errors.New("artifact is not a bounded regular file")
		}
		data, err := io.ReadAll(io.LimitReader(file, int64(contract.MaxArtifacts-total)+1))
		closeErr := file.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		total += len(data)
		if total > contract.MaxArtifacts {
			return nil, errors.New("artifact total exceeds 8 MiB")
		}
		artifacts[name] = data
	}
	return artifacts, nil
}
