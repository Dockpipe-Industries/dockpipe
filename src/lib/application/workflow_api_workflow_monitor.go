package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const localCommandWorkflow = "reviewed-command.yml"
const localCommandArguments = "arguments.json"
const localProfileWorkflow = "command-profile.yml"
const localProfileReference = "profile.json"

func startEmbeddedWorkflowWorker(ctx context.Context, workspace, executable string, profiles map[string]commandProfile, features remote.LocalWorkerFeatures) (*remote.LocalWorkflowMonitor, error) {
	tempRoot, err := resolveStateOutsideWorkspace(workspace, os.TempDir())
	if err != nil {
		cacheRoot, cacheErr := os.UserCacheDir()
		if cacheErr != nil {
			return nil, errors.New("could not locate temporary monitor state outside the served workspace")
		}
		tempRoot, err = resolveStateOutsideWorkspace(workspace, filepath.Join(cacheRoot, "dockpipe", "workflow-monitors"))
		if err != nil {
			return nil, fmt.Errorf("select private monitor state outside the served workspace: %w", err)
		}
		if err := infrastructure.PreparePrivateDirectory(tempRoot); err != nil {
			return nil, err
		}
	}
	features.TempDirectory = tempRoot
	return remote.StartLocalWorkflowMonitor(ctx, features, executable, func(ctx context.Context, profile contract.Profile, id string, liveLog io.Writer) contract.Result {
		var output workflowOutput
		started := time.Now()
		run := executeEmbeddedJob(ctx, workspace, executable, profiles, profile, id, io.MultiWriter(liveLog, &output))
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
		result.Log, result.LogTruncated = output.text()
		if result.Log == "" && run.FailureReason != "" {
			result.Log = run.FailureReason
		}
		result.FinishedAt = time.Now()
		return result
	})
}

func executeEmbeddedJob(ctx context.Context, workspace, executable string, profiles map[string]commandProfile, profile contract.Profile, id string, output io.Writer) api.Run {
	if len(profile.CLIArguments) >= 2 && profile.CLIArguments[0] == "workflow" && profile.CLIArguments[1] == "test-delivered" {
		if executable == "" {
			return api.Run{Status: "failed", FailureReason: "the embedded workflow test worker is unavailable"}
		}
		return executeMonitoredCommand(ctx, profile.Workdir, commandProfile{Executable: executable, Arguments: profile.CLIArguments}, output)
	}
	switch filepath.Base(profile.WorkflowFile) {
	case localCommandWorkflow:
		if executable == "" {
			return api.Run{Status: "failed", FailureReason: "command revisions are disabled"}
		}
		data, err := os.ReadFile(filepath.Join(profile.Workdir, localCommandArguments))
		var arguments []string
		if err != nil || json.Unmarshal(data, &arguments) != nil || len(arguments) == 0 {
			return api.Run{Status: "failed", FailureReason: "could not open the staged command arguments"}
		}
		return executeMonitoredCommand(ctx, workspace, commandProfile{Executable: executable, Arguments: arguments}, output)
	case localProfileWorkflow:
		data, err := os.ReadFile(filepath.Join(profile.Workdir, localProfileReference))
		var reference commandProfileReference
		if err != nil || json.Unmarshal(data, &reference) != nil {
			return api.Run{Status: "failed", FailureReason: "could not read the staged command profile"}
		}
		command, ok := profiles[reference.Name]
		if !ok || reference.Digest != commandProfileDigest(command) {
			return api.Run{Status: "failed", FailureReason: "the configured command profile does not match the approved job"}
		}
		return executeMonitoredCommand(ctx, workspace, command, output)
	}
	source, err := readWorkflowServiceFile(profile.WorkflowFile)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not open the staged workflow"}
	}
	artifactRoot := ""
	if len(profile.Artifacts) != 0 {
		artifactRoot = profile.Workdir
	}
	return executeSubmittedWorkflow(ctx, workspace, source, id, artifactRoot, output)
}

func runEmbeddedWorkspaceBundle(ctx context.Context, monitor *remote.LocalWorkflowMonitor, bundle contract.Bundle, id string) api.Run {
	if reservedWorkflowCarrier(bundle.WorkflowFile) {
		return api.Run{Status: "failed", FailureReason: "the workspace workflow entry uses a reserved command carrier name"}
	}
	return runEmbeddedBundle(ctx, monitor, bundle, id)
}

func reservedWorkflowCarrier(entry string) bool {
	switch filepath.Base(entry) {
	case localCommandWorkflow, localProfileWorkflow:
		return true
	default:
		return false
	}
}

func runEmbeddedBundle(ctx context.Context, monitor *remote.LocalWorkflowMonitor, bundle contract.Bundle, id string) api.Run {
	request, err := authorizeEmbeddedBundle(monitor, bundle, id)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not record the local operation grant"}
	}
	return runMonitoredBundle(ctx, monitor.Client, request)
}

func authorizeEmbeddedBundle(monitor *remote.LocalWorkflowMonitor, bundle contract.Bundle, id string) (contract.SubmitRequest, error) {
	digest, err := bundle.Digest()
	if err != nil {
		return contract.SubmitRequest{}, err
	}
	submission := contract.Submission{ID: id, Node: monitor.Target.Node, Target: monitor.Target, BundleHash: digest}
	if err := monitor.AuthorizeSubmission(submission); err != nil {
		return contract.SubmitRequest{}, err
	}
	return contract.SubmitRequest{Submission: submission, Bundle: &bundle}, nil
}

func runEmbeddedCommand(ctx context.Context, monitor *remote.LocalWorkflowMonitor, arguments []string, id string) api.Run {
	data, err := json.Marshal(arguments)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not encode the approved arguments"}
	}
	// The regular delivery validator requires a workflow file. The carrier
	// exits unsuccessfully if it ever reaches a generic workflow executor.
	carrier := []byte("name: reviewed-command\nsteps:\n  - kind: host\n    cmd: 'exit 1'\n")
	bundle := contract.Bundle{WorkflowFile: localCommandWorkflow, Files: []contract.BundleFile{
		{Path: localCommandWorkflow, Data: carrier}, {Path: localCommandArguments, Data: data},
	}}
	return runEmbeddedBundle(ctx, monitor, bundle, id)
}

func inlineWorkflowBundle(revision api.Revision) contract.Bundle {
	return contract.Bundle{
		WorkflowFile: "config.yml",
		Files:        []contract.BundleFile{{Path: "config.yml", Data: []byte(revision.YAML)}},
		Artifacts:    revision.Artifacts,
	}
}

func monitoredWorkflow(workspace, state string, target api.WorkflowWorker) (workflowapi.Execute, string, error) {
	if !filepath.IsAbs(state) {
		return nil, "", errors.New("monitored workflows require an absolute scoped broker state path")
	}
	state, err := resolveStateOutsideWorkspace(workspace, state)
	if err != nil {
		return nil, "", err
	}
	worker := contract.FeatureTarget{Node: target.Node, Fingerprint: target.Fingerprint, Generation: target.Generation}
	if worker.Validate() != nil || target.Root != "" && !contract.ValidID(target.Root) {
		return nil, "", errors.New("monitored workflows require an exact worker identity and a valid optional root grant")
	}
	client, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		return nil, "", err
	}
	client.HTTP.CloseIdleConnections()

	return func(ctx context.Context, revision api.Revision, id string) api.Run {
		client, err := remotecmd.OpenScopedClient(state)
		if err != nil {
			return api.Run{Status: "failed", FailureReason: "could not open the scoped broker session"}
		}
		defer client.HTTP.CloseIdleConnections()
		return runMonitoredWorkflow(ctx, client, revision, id, worker, target.Root)
	}, state, nil
}

func runMonitoredWorkflow(ctx context.Context, client *remote.Client, revision api.Revision, id string, target contract.FeatureTarget, root string) api.Run {
	request, err := monitoredWorkflowRequest(revision, id, target, root)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "could not build the reviewed workflow bundle"}
	}
	return runMonitoredBundle(ctx, client, request)
}

func monitoredWorkflowRequest(revision api.Revision, id string, target contract.FeatureTarget, root string) (contract.SubmitRequest, error) {
	bundle := inlineWorkflowBundle(revision)
	if revision.WorkspaceDelivery != nil {
		bundle = revision.WorkspaceDelivery.Bundle
	}
	digest, err := bundle.Digest()
	if err != nil {
		return contract.SubmitRequest{}, err
	}
	submission := contract.Submission{ID: id, Node: target.Node, Target: target, Root: root, BundleHash: digest}
	return contract.SubmitRequest{Submission: submission, Bundle: &bundle}, nil
}

func reconcileBrokerRun(ctx context.Context, configuredState, profileState string, revision api.Revision, id string, cancelRequested bool) (api.Run, bool) {
	var client *remote.Client
	var request contract.SubmitRequest
	var err error
	if revision.PairedProfile != nil {
		request = pairedProfileRequest(*revision.PairedProfile, id)
		client, err = openPairedProfileBroker(profileState, revision.PairedProfile.BrokerFingerprint)
	} else {
		worker := revision.Worker
		target := contract.FeatureTarget{Node: worker.Node, Fingerprint: worker.Fingerprint, Generation: worker.Generation}
		request, err = monitoredWorkflowRequest(revision, id, target, worker.Root)
		if err == nil {
			client, err = remotecmd.OpenScopedClient(configuredState)
		}
	}
	if err != nil {
		return api.Run{}, false
	}
	defer client.HTTP.CloseIdleConnections()

	authority := workflowapi.BrokerSubmissionAuthority(ctx)
	if authority != "" && authority != brokerSubmissionAuthority(client) {
		return api.Run{}, false
	}
	return reconcileMonitoredSubmission(ctx, client, request.Submission, cancelRequested, authority != "")
}

func brokerSubmissionAuthority(client *remote.Client) string {
	if client.Identity == nil {
		return ""
	}
	broker := remoteidentity.Fingerprint(client.BrokerKey)
	caller := remoteidentity.Fingerprint(client.Identity.PublicKey)
	if broker == "" || caller == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(broker + caller))
	return hex.EncodeToString(digest[:])
}

func reconcileMonitoredSubmission(ctx context.Context, client *remote.Client, submission contract.Submission, cancelRequested, allowFence bool) (api.Run, bool) {
	job, err := readRemoteJob(ctx, client, "/v1/job", remoteJobRef{ID: submission.ID})
	if err != nil {
		if !allowFence {
			return api.Run{}, false
		}
		// A missing or unconfirmed lookup cannot rule out late admission.
		// Only the broker can durably close admission for this exact ID.
		var receipt contract.SubmissionFenceResult
		if err := client.Call(ctx, contract.SubmissionFencePath, submission, &receipt); err != nil || !receipt.Fenced {
			return api.Run{}, false
		}
		if cancelRequested {
			return api.Run{Status: "cancelled", CancelRequested: true}, true
		}
		return api.Run{Status: "failed", FailureReason: "the broker fenced the workflow submission before admission"}, true
	}

	if job.Submission != submission || job.Status == "unknown" {
		return api.Run{}, false
	}
	if result, confirmed := observedResult(ctx, job); confirmed {
		return result, true
	}
	if cancelRequested {
		result, confirmed := cancelMonitoredWorkflow(ctx, client, submission, true)
		return result, confirmed && result.Status != "unknown"
	}
	return api.Run{}, false
}

var errUnconfirmedSubmission = errors.New("broker submission could not be confirmed")

func submitMonitoredJob(ctx context.Context, client *remote.Client, request contract.SubmitRequest) (contract.Job, error) {
	var job contract.Job
	err := client.Call(ctx, "/v1/submit", request, &job)
	if err == nil {
		if job.Submission != request.Submission {
			return contract.Job{}, errUnconfirmedSubmission
		}
		return job, nil
	}
	if remote.IsAccessDenied(err) || remote.IsWorkflowMutationNotDispatched(err) {
		return contract.Job{}, err
	}

	// A lost reply can follow successful admission. Reconcile the original
	// signed submission by ID without sending another write.
	lookup, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		observed, lookupErr := readRemoteJob(lookup, client, "/v1/job", remoteJobRef{ID: request.ID})
		if lookupErr == nil {
			if observed.Submission == request.Submission {
				return observed, nil
			}
			// A signed rejection is definitive once the same broker
			// proves the ID already belongs to a different submission.
			if remote.IsAuthenticatedRejection(err) {
				return contract.Job{}, err
			}
			return contract.Job{}, errUnconfirmedSubmission
		}
		select {
		case <-lookup.Done():
			return contract.Job{}, errUnconfirmedSubmission
		case <-ticker.C:
		}
	}
}

func runMonitoredBundle(ctx context.Context, client *remote.Client, request contract.SubmitRequest) api.Run {
	if !workflowapi.BindBrokerSubmission(ctx, brokerSubmissionAuthority(client)) {
		return api.Run{Status: "failed", FailureReason: "could not record the broker submission authority"}
	}

	submission := request.Submission
	reference := remoteJobRef{ID: submission.ID}
	job, err := submitMonitoredJob(ctx, client, request)
	if remote.IsAccessDenied(err) {
		return api.Run{Status: "failed", FailureReason: "broker denied the workflow grant"}
	}
	if remote.IsWorkflowMutationNotDispatched(err) {
		return api.Run{Status: "failed", FailureReason: "could not send the workflow submission to the broker"}
	}
	if remote.IsAuthenticatedRejection(err) {
		return api.Run{Status: "failed", FailureReason: "the broker already bound this run ID to different work"}
	}
	if err != nil && ctx.Err() == nil {
		return api.Run{Status: "unknown", FailureReason: err.Error()}
	}

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if job.Submission == submission {
			if result, done := observedResult(ctx, job); done {
				return result
			}
		} else if job.ID != "" {
			return api.Run{Status: "unknown", FailureReason: "broker returned a different workflow submission"}
		}
		select {
		case <-ctx.Done():
			cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			result, done := cancelMonitoredWorkflow(cancelCtx, client, submission, false)
			cancel()
			if done {
				return result
			}
			return api.Run{Status: "unknown", FailureReason: "broker completion remains unconfirmed; inspect the Dockpipe job by run ID"}
		case <-ticker.C:
			job, _ = readRemoteJob(ctx, client, "/v1/job", reference)
		}
	}
}

func cancelMonitoredWorkflow(ctx context.Context, client *remote.Client, submission contract.Submission, allowReplay bool) (api.Run, bool) {
	if !contract.ValidID(submission.ID) {
		return api.Run{}, false
	}
	reference := remoteJobRef{ID: submission.ID}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	cancelSent := false
	for ctx.Err() == nil {
		var job contract.Job
		err := client.Call(ctx, "/v1/job", reference, &job)
		if remote.IsAccessDenied(err) || remote.IsAuthenticatedRejection(err) || errors.Is(err, remote.ErrOperatorLocked) {
			return api.Run{}, false
		}
		if err == nil {
			if job.Submission != submission {
				return api.Run{}, false
			}
			if result, done := observedResult(ctx, job); done {
				return result, true
			}

			if !cancelSent && !job.Resolved() && !job.CancelRequested {
				cancelRequest := contract.JobCancelRequest{ID: submission.ID}
				reserved := workflowapi.MarkBrokerCancellation(ctx, true)
				replay := !reserved && allowReplay && workflowapi.BrokerCancellationMayHaveBeenSent(ctx)
				if replay {
					// Only a broker that checks this exact submission before
					// mutation can resolve an uncertain earlier dispatch.
					cancelRequest.Submission = &submission
				}
				if reserved || replay {
					cancelSent = true
					var reply contract.Job
					if err := client.Call(ctx, "/v1/cancel", cancelRequest, &reply); err != nil {
						if remote.IsWorkflowMutationNotDispatched(err) {
							if reserved {
								workflowapi.MarkBrokerCancellation(ctx, false)
							}
							cancelSent = false
						} else {
							// Re-read the exact submission after an ambiguous reply.
							continue
						}
					} else if reply.Submission != submission {
						return api.Run{}, false
					} else if result, done := observedResult(ctx, reply); done {
						return result, true
					}
				}
			}
		}

		select {
		case <-ctx.Done():
			return api.Run{}, false
		case <-ticker.C:
		}
	}

	return api.Run{}, false
}

func observedResult(ctx context.Context, job contract.Job) (api.Run, bool) {
	result, done := monitoredResult(job)
	if done {
		workflowapi.ObserveTerminalJob(ctx, job)
	}
	return result, done
}

func monitoredResult(job contract.Job) (api.Run, bool) {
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
	run.CancelRequested = job.CancelRequested
	if job.Result != nil {
		exitCode := job.Result.ExitCode
		run.ExitCode = &exitCode
		run.Output, run.Truncated = boundedRunResultLog(job.Result.Log, job.Result.LogTruncated)
	} else if job.Status == "success" || job.Status == "failure" {
		// Submission and cancellation return metadata without the result.
		return api.Run{}, false
	}
	return run, true
}
