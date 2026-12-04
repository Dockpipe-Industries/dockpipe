package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"
	"unicode/utf8"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerRemote(ctx context.Context, registry workflowapi.Capabilities, name, state string) error {
	if name == "desktop" {
		err := registerDesktopSetup(registry, state)
		if err != nil || state == "" {
			return err
		}
	}
	if !filepath.IsAbs(state) {
		return errors.New("an absolute scoped_remote_state directory is required")
	}

	switch name {
	case "remote":
		if err := registerRemoteSetup(registry, state); err != nil {
			return err
		}
		if err := registerRemoteCatalog(registry, state, "dockpipe.remote.catalog", "List authorized remote feature targets.", (*remote.Client).FeatureCatalog); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.remote.submit", "Submit an exact prepared remote feature operation.", (*remote.Client).SubmitFeature); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.remote.status", "Retrieve an exact submitted remote feature operation.", (*remote.Client).FeatureStatus); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.remote.cancel", "Request cancellation of an exact remote feature operation.", (*remote.Client).CancelFeatureIntent); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.git.remote.prepare", "Prepare Git work for an exact granted worker and repository.", prepareRemoteGit); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.files.remote.prepare", "Prepare a file operation for an exact granted worker and root.", prepareRemoteFile); err != nil {
			return err
		}
		if err := registerRemoteObservability(registry, state); err != nil {
			return err
		}
		if err := registerRemoteApps(registry, state); err != nil {
			return err
		}
		return registerRemoteWorkflows(registry, state)
	case "desktop":
		if err := registerRemoteCatalog(registry, state, "dockpipe.desktop.catalog", "List authorized remote desktop providers and readiness.", (*remote.Client).DesktopCatalog); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.desktop.open", "Open an admitted remote desktop session.", (*remote.Client).OpenDesktop); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.desktop.status", "Read status for a captured remote desktop session.", (*remote.Client).DesktopStatus); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.desktop.pulse", "Renew an admitted remote desktop session lease.", (*remote.Client).PulseDesktop); err != nil {
			return err
		}
		if err := registerRemoteCall(registry, state, "dockpipe.desktop.close", "Close a captured remote desktop session.", (*remote.Client).CloseDesktop); err != nil {
			return err
		}
		return registerDesktopViewer(ctx, registry, state)
	default:
		return errors.New("unknown scoped remote capability")
	}
}

func prepareRemoteWorkspace(ctx context.Context, client *remote.Client, target contract.FeatureTarget, rootID, action string, input any) (contract.FeatureRequest, error) {
	if contract.FeatureAccess(action) == "" || !contract.ValidID(rootID) || target.Validate() != nil {
		return contract.FeatureRequest{}, capabilityDenied()
	}
	peers, err := client.FeatureCatalog(ctx)
	if err != nil {
		return contract.FeatureRequest{}, err
	}
	for _, peer := range peers {
		if peer.Target != target {
			continue
		}
		for _, root := range peer.Roots {
			if root.ID == rootID && root.AllowsWorkspaceFeature(action) {
				return newFeatureRequest(target, rootID, action, input)
			}
		}
	}
	return contract.FeatureRequest{}, capabilityDenied()
}

func newFeatureRequest(target contract.FeatureTarget, rootID, action string, input any) (contract.FeatureRequest, error) {
	// Keep object keys ordered when clients decode and re-encode the request.
	// The broker digest covers the exact encoded bytes.
	encoded, err := json.Marshal(input)
	if err != nil {
		return contract.FeatureRequest{}, err
	}
	var fields map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&fields); err != nil {
		return contract.FeatureRequest{}, err
	}
	return remote.NewFeatureRequest(target, rootID, action, fields, time.Now().Add(time.Minute))
}

func workflowWorkerCatalog[Entry any](ctx context.Context, request api.CatalogRequest, local *remote.Client, state string,
	read func(*remote.Client, context.Context) ([]Entry, error)) ([]Entry, error) {
	if request.Source != "" && request.Source != "local" && request.Source != "paired" {
		return nil, &api.APIError{Status: http.StatusBadRequest, Message: "catalog source must be local or paired"}
	}

	entries := make([]Entry, 0)
	available := false
	var sourceErrors error
	if request.Source != "paired" && local != nil {
		localEntries, err := read(local, ctx)
		if err == nil {
			entries = append(entries, localEntries...)
			available = true
		}
		sourceErrors = err
	}
	if request.Source != "local" && state != "" {
		paired, err := remotecmd.OpenScopedClient(state)
		if err == nil {
			defer paired.HTTP.CloseIdleConnections()
			var pairedEntries []Entry
			pairedEntries, err = read(paired, ctx)
			if err == nil {
				entries = append(entries, pairedEntries...)
				available = true
			}
		}
		sourceErrors = errors.Join(sourceErrors, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if available {
		return entries, nil
	}
	if sourceErrors != nil {
		return nil, sourceErrors
	}
	return nil, &api.APIError{Status: http.StatusServiceUnavailable, Message: "requested catalog source is unavailable"}
}

func registerRemoteCatalog[Output any](registry workflowapi.Capabilities, state, name, description string, call func(*remote.Client, context.Context) (Output, error)) error {
	return registerRemoteCall(registry, state, name, description,
		func(client *remote.Client, ctx context.Context, _ noCapabilityArguments) (Output, error) {
			return call(client, ctx)
		})
}

func registerRemoteCall[Input, Output any](registry workflowapi.Capabilities, state, name, description string, call func(*remote.Client, context.Context, Input) (Output, error)) error {
	return workflowapi.Register(registry, name, description, func(ctx context.Context, input Input) (Output, error) {
		client, err := remotecmd.OpenScopedClient(state)
		if err != nil {
			var empty Output
			return empty, err
		}
		defer client.HTTP.CloseIdleConnections()

		return call(client, ctx, input)
	})
}

type remoteJobRef = api.RemoteJobReference

func registerRemoteWorkflows(registry workflowapi.Capabilities, state string) error {
	if err := registerRemoteCatalog(registry, state, "dockpipe.remote.workflow.catalog", "List authorized installed workflow and CLI profiles on exact worker identities.", (*remote.Client).InstalledWorkflowCatalog); err != nil {
		return err
	}
	if err := registerRemoteCatalog(registry, state, "dockpipe.remote.workflow.jobs", "List recent paired jobs visible to this scoped caller.",
		func(client *remote.Client, ctx context.Context) ([]contract.Job, error) {
			var jobs []contract.Job
			err := client.Call(ctx, "/v1/jobs", struct{}{}, &jobs)
			return jobs, err
		}); err != nil {
		return err
	}
	if err := registerRemoteCall(registry, state, "dockpipe.remote.workflow.start", "Run a granted installed profile on a captured worker. Installed CLI profiles require an exact reviewed argv digest.", startRemoteInstalledWorkflow); err != nil {
		return err
	}
	if err := registerRemoteCall(registry, state, "dockpipe.remote.workflow.status", "Retrieve authorized remote workflow status and result metadata by job ID. Fetch artifact bytes through the artifact read capability.",
		func(client *remote.Client, ctx context.Context, request remoteJobRef) (contract.Job, error) {
			return readRemoteJobMetadata(ctx, client, "/v1/job", request)
		}); err != nil {
		return err
	}
	if err := registerRemoteCall(registry, state, "dockpipe.remote.workflow.log", "Read the bounded live log of an authorized paired job.",
		func(client *remote.Client, ctx context.Context, request remoteJobRef) (contract.LiveLogView, error) {
			if !contract.ValidID(request.ID) {
				return contract.LiveLogView{}, errors.New("a bounded job ID is required")
			}
			var log contract.LiveLogView
			err := client.Call(ctx, "/v1/job-log", request, &log)
			return log, err
		}); err != nil {
		return err
	}
	if err := registerRemoteArtifacts(registry, state); err != nil {
		return err
	}
	return registerRemoteCall(registry, state, "dockpipe.remote.workflow.cancel", "Request cancellation of an authorized remote workflow job by ID.",
		func(client *remote.Client, ctx context.Context, request remoteJobRef) (contract.Job, error) {
			return readRemoteJobMetadata(ctx, client, "/v1/cancel", request)
		})
}

func readRemoteJobMetadata(ctx context.Context, client *remote.Client, route string, request remoteJobRef) (contract.Job, error) {
	job, err := readRemoteJob(ctx, client, route, request)
	return remoteJobMetadata(job), err
}

func remoteJobMetadata(job contract.Job) contract.Job {
	if job.Result != nil {
		job.Result.Artifacts = nil
		job.Result.Log, job.Result.LogTruncated = boundedRunResultLog(job.Result.Log, job.Result.LogTruncated)
	}
	return job
}

func startRemoteInstalledWorkflow(client *remote.Client, ctx context.Context, request contract.Submission) (contract.Job, error) {
	if request.Target.Validate() != nil || request.Profile == "" || request.BundleHash != "" || request.Validate() != nil {
		return contract.Job{}, errors.New("an exact worker and installed workflow profile are required")
	}

	job, err := submitMonitoredJob(ctx, client, contract.SubmitRequest{Submission: request})
	return remoteJobMetadata(job), err
}

func readRemoteJob(ctx context.Context, client *remote.Client, route string, request remoteJobRef) (contract.Job, error) {
	if !contract.ValidID(request.ID) {
		return contract.Job{}, errors.New("a bounded job ID is required")
	}
	var job contract.Job
	if err := client.Call(ctx, route, request, &job); err != nil {
		return contract.Job{}, err
	}
	if job.ID != request.ID {
		return contract.Job{}, errors.New("broker returned a different job ID")
	}

	return job, nil
}

// Broker logs have already passed through JSON decoding, which produces valid UTF-8.
func boundedRunResultLog(log string, truncated bool) (string, bool) {
	limit := workflowapi.MaxOutputBytes
	if len(log) <= limit {
		return log, truncated
	}
	for !utf8.RuneStart(log[limit]) {
		limit--
	}
	return log[:limit], true
}
