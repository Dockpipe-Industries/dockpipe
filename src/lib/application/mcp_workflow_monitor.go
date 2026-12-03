package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const localCommandWorkflow = "mcp-command.yml"
const localCommandArguments = "arguments.json"

func embeddedMCPWorkflow(ctx context.Context, workspace, executable string, capabilities workflowapi.Capabilities) (*remote.LocalWorkflowMonitor, error) {
	monitor, err := remote.StartLocalWorkflowMonitor(ctx, func(ctx context.Context, profile contract.Profile, id string, liveLog io.Writer) contract.Result {
		var output workflowOutput
		started := time.Now()
		run := executeEmbeddedMCPJob(ctx, workspace, executable, profile, id, io.MultiWriter(liveLog, &output))
		result := contract.Result{Status: "failure", ExitCode: -1, OS: runtime.GOOS, Architecture: runtime.GOARCH, StartedAt: started}
		switch run.Status {
		case "succeeded":
			result.Status = "success"
		case "cancelled":
			if errors.Is(context.Cause(ctx), context.Canceled) {
				result.Status = "cancelled"
			} else {
				result.Status = "unknown"
			}
		}
		if run.ExitCode != nil {
			result.ExitCode = *run.ExitCode
		}
		result.Log = string(output.data)
		if result.Log == "" && run.FailureReason != "" {
			result.Log = run.FailureReason
		}
		result.LogTruncated = output.truncated
		result.FinishedAt = time.Now()
		return result
	})
	if err != nil {
		return nil, err
	}
	if err := workflowapi.Register(capabilities, "dockpipe.run.monitor", "Read the queued job and exact worker identity from the local Dockpipe broker monitor.",
		func(ctx context.Context, input api.RunRequest) (contract.Job, error) {
			return readMCPRemoteJob(ctx, monitor.Client, "/v1/job", mcpRemoteJobRef{ID: input.RunID})
		}); err != nil {
		monitor.Close()
		return nil, err
	}
	return monitor, nil
}

func executeEmbeddedMCPJob(ctx context.Context, workspace, executable string, profile contract.Profile, id string, output io.Writer) api.Run {
	if filepath.Base(profile.WorkflowFile) == localCommandWorkflow {
		if executable == "" {
			return api.Run{Status: "failed", FailureReason: "command revisions are disabled"}
		}
		data, err := os.ReadFile(filepath.Join(profile.Workdir, localCommandArguments))
		var arguments []string
		if err != nil || json.Unmarshal(data, &arguments) != nil || len(arguments) == 0 {
			return api.Run{Status: "failed", FailureReason: "could not open the staged command arguments"}
		}
		return executeMCPCommandRevision(ctx, workspace, executable, arguments, output)
	}
	source, err := readMCPWorkflowFile(profile.WorkflowFile)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not open the staged workflow"}
	}
	return executeMCPWorkflow(ctx, workspace, source, id, output)
}

func runEmbeddedMCPBundle(ctx context.Context, monitor *remote.LocalWorkflowMonitor, bundle contract.Bundle, id string) api.Run {
	digest, err := bundle.Digest()
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not build the reviewed operation bundle"}
	}
	if err := monitor.AllowReviewedBundle(digest); err != nil {
		return api.Run{Status: "failed", FailureReason: "could not record the local operation grant"}
	}
	return runMonitoredMCPBundle(ctx, monitor.Client, bundle, digest, id, monitor.Target, "")
}

func runEmbeddedMCPCommand(ctx context.Context, monitor *remote.LocalWorkflowMonitor, arguments []string, id string) api.Run {
	data, err := json.Marshal(arguments)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not encode the approved arguments"}
	}
	// The regular delivery validator requires a workflow file. The carrier
	// exits unsuccessfully if it ever reaches a generic workflow executor.
	carrier := []byte("name: mcp-command\nsteps:\n  - kind: host\n    cmd: 'exit 1'\n")
	bundle := contract.Bundle{WorkflowFile: localCommandWorkflow, Files: []contract.BundleFile{
		{Path: localCommandWorkflow, Data: carrier}, {Path: localCommandArguments, Data: data},
	}}
	return runEmbeddedMCPBundle(ctx, monitor, bundle, id)
}

func inlineMCPBundle(source string) contract.Bundle {
	return contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{{Path: "config.yml", Data: []byte(source)}}}
}

func monitoredMCPWorkflow(workspace, state string, target api.WorkflowWorker) (workflowapi.Execute, error) {
	if !filepath.IsAbs(state) {
		return nil, errors.New("monitored workflows require an absolute scoped broker state path")
	}
	state, err := mcpPathOutsideWorkspace(workspace, state)
	if err != nil {
		return nil, err
	}
	worker := contract.FeatureTarget{Node: target.Node, Fingerprint: target.Fingerprint, Generation: target.Generation}
	if worker.Validate() != nil || target.Root != "" && !contract.ValidID(target.Root) {
		return nil, errors.New("monitored workflows require an exact worker identity and a valid optional root grant")
	}
	client, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		return nil, err
	}
	client.HTTP.CloseIdleConnections()

	return func(ctx context.Context, source, id string) api.Run {
		client, err := remotecmd.OpenScopedClient(state)
		if err != nil {
			return api.Run{Status: "failed", FailureReason: "could not open the scoped broker session"}
		}
		defer client.HTTP.CloseIdleConnections()
		return runMonitoredMCPWorkflow(ctx, client, source, id, worker, target.Root)
	}, nil
}

func runMonitoredMCPWorkflow(ctx context.Context, client *remote.Client, source, id string, target contract.FeatureTarget, root string) api.Run {
	bundle := inlineMCPBundle(source)
	digest, err := bundle.Digest()
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not build the reviewed workflow bundle"}
	}
	return runMonitoredMCPBundle(ctx, client, bundle, digest, id, target, root)
}

func runMonitoredMCPBundle(ctx context.Context, client *remote.Client, bundle contract.Bundle, digest, id string, target contract.FeatureTarget, root string) api.Run {
	submission := contract.Submission{ID: id, Node: target.Node, Target: target, Root: root, BundleHash: digest}
	reference := mcpRemoteJobRef{ID: id}
	var job contract.Job
	err := client.Call(ctx, "/v1/submit", contract.SubmitRequest{Submission: submission, Bundle: &bundle}, &job)
	if err != nil {
		if remote.IsAccessDenied(err) {
			return api.Run{Status: "failed", FailureReason: "broker denied the workflow grant"}
		}
		// The reply can be lost after the broker commits the job. Only read
		// the known ID after an ambiguous reply. Never submit it again here.
		job, err = readMCPRemoteJob(ctx, client, "/v1/job", reference)
		if err != nil && ctx.Err() == nil {
			return api.Run{Status: "unknown", FailureReason: "broker submission could not be confirmed"}
		}
	}

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if job.Submission == submission {
			if result, done := monitoredMCPResult(job); done {
				return result
			}
		} else if job.ID != "" {
			return api.Run{Status: "unknown", FailureReason: "broker returned a different workflow submission"}
		}
		select {
		case <-ctx.Done():
			cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			result, done := cancelMonitoredMCPWorkflow(cancelCtx, client, submission, reference)
			cancel()
			if done {
				return result
			}
			return api.Run{Status: "unknown", FailureReason: "broker completion remains unconfirmed; inspect the Dockpipe job by run ID"}
		case <-ticker.C:
			job, _ = readMCPRemoteJob(ctx, client, "/v1/job", reference)
		}
	}
}

func cancelMonitoredMCPWorkflow(ctx context.Context, client *remote.Client, submission contract.Submission, reference mcpRemoteJobRef) (api.Run, bool) {
	job, err := readMCPRemoteJob(ctx, client, "/v1/job", reference)
	if err != nil || job.Submission != submission {
		return api.Run{}, false
	}
	if result, done := monitoredMCPResult(job); done {
		return result, true
	}
	job, err = readMCPRemoteJob(ctx, client, "/v1/cancel", reference)
	if err != nil || job.Submission != submission {
		return api.Run{}, false
	}
	for {
		if result, done := monitoredMCPResult(job); done {
			return result, true
		}
		select {
		case <-ctx.Done():
			return api.Run{}, false
		case <-time.After(200 * time.Millisecond):
			job, err = readMCPRemoteJob(ctx, client, "/v1/job", reference)
			if err != nil || job.Submission != submission {
				return api.Run{}, false
			}
		}
	}
}

func monitoredMCPResult(job contract.Job) (api.Run, bool) {
	var run api.Run
	switch job.Status {
	case "success":
		run.Status = "succeeded"
	case "failure":
		run.Status = "failed"
		run.FailureReason = "worker reported a failure"
	case "cancelled":
		run.Status = "cancelled"
	case "unknown":
		run.Status = "unknown"
		run.FailureReason = "worker completion is unknown; inspect the Dockpipe job by run ID"
	default:
		return run, false
	}
	if job.Result != nil {
		exitCode := job.Result.ExitCode
		run.ExitCode = &exitCode
		run.Output = job.Result.Log[:min(len(job.Result.Log), workflowapi.MaxOutputBytes)]
		run.Truncated = job.Result.LogTruncated || len(run.Output) != len(job.Result.Log)
	} else if job.Status == "success" || job.Status == "failure" {
		// Submission and cancellation return metadata without the result.
		return api.Run{}, false
	}
	return run, true
}
