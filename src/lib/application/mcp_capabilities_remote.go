package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"
	"unicode/utf8"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPRemote(ctx context.Context, registry workflowapi.Capabilities, name, state string) error {
	if name == "desktop" {
		err := registerMCPDesktopSetup(registry, state)
		if err != nil || state == "" {
			return err
		}
	}
	if !filepath.IsAbs(state) {
		return errors.New("an absolute scoped_remote_state directory is required")
	}

	switch name {
	case "remote":
		if err := registerMCPRemoteSetup(registry, state); err != nil {
			return err
		}
		if err := registerMCPRemoteCatalog(registry, state, "dockpipe.remote.catalog", "List authorized remote feature targets.", (*remote.Client).FeatureCatalog); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.submit", "Submit an exact prepared remote feature operation.", (*remote.Client).SubmitFeature); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.status", "Retrieve an exact submitted remote feature operation.", (*remote.Client).FeatureStatus); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.cancel", "Request cancellation of an exact remote feature operation.", (*remote.Client).CancelFeatureIntent); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.git.remote.prepare", "Prepare Git work for an exact granted worker and repository.", prepareMCPRemoteGit); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.files.remote.prepare", "Prepare a file operation for an exact granted worker and root.", prepareMCPRemoteFile); err != nil {
			return err
		}
		if err := registerMCPRemoteObservability(registry, state); err != nil {
			return err
		}
		if err := registerMCPRemoteApps(registry, state); err != nil {
			return err
		}
		return registerMCPRemoteWorkflows(registry, state)
	case "desktop":
		if err := registerMCPRemoteCatalog(registry, state, "dockpipe.desktop.catalog", "List authorized remote desktop providers and readiness.", (*remote.Client).DesktopCatalog); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.desktop.open", "Open an admitted remote desktop session.", (*remote.Client).OpenDesktop); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.desktop.status", "Read status for a captured remote desktop session.", (*remote.Client).DesktopStatus); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.desktop.pulse", "Renew an admitted remote desktop session lease.", (*remote.Client).PulseDesktop); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.desktop.close", "Close a captured remote desktop session.", (*remote.Client).CloseDesktop); err != nil {
			return err
		}
		return registerMCPDesktopViewer(ctx, registry, state)
	default:
		return errors.New("unknown scoped remote capability")
	}
}

func prepareMCPRemoteWorkspace(ctx context.Context, client *remote.Client, target contract.FeatureTarget, rootID, action string, input any) (contract.FeatureRequest, error) {
	if contract.FeatureAccess(action) == "" || !contract.ValidID(rootID) || target.Validate() != nil {
		return contract.FeatureRequest{}, deniedMCPAction()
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
				return newMCPFeatureRequest(target, rootID, action, input)
			}
		}
	}
	return contract.FeatureRequest{}, deniedMCPAction()
}

func newMCPFeatureRequest(target contract.FeatureTarget, rootID, action string, input any) (contract.FeatureRequest, error) {
	// MCP structured content is decoded as a JSON object. Stable key order
	// preserves the exact bytes covered by the broker digest on that round trip.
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

func registerMCPRemoteCatalog[Output any](registry workflowapi.Capabilities, state, name, description string, call func(*remote.Client, context.Context) (Output, error)) error {
	return registerMCPRemoteCall(registry, state, name, description,
		func(client *remote.Client, ctx context.Context, _ mcpNoArguments) (Output, error) {
			return call(client, ctx)
		})
}

func registerMCPRemoteCall[Input, Output any](registry workflowapi.Capabilities, state, name, description string, call func(*remote.Client, context.Context, Input) (Output, error)) error {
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

type mcpRemoteJobRef = api.RemoteJobReference

func registerMCPRemoteWorkflows(registry workflowapi.Capabilities, state string) error {
	if err := registerMCPRemoteCatalog(registry, state, "dockpipe.remote.workflow.catalog", "List authorized installed workflow and CLI profiles on exact worker identities.", (*remote.Client).InstalledWorkflowCatalog); err != nil {
		return err
	}
	if err := registerMCPRemoteCatalog(registry, state, "dockpipe.remote.workflow.jobs", "List recent paired jobs visible to this scoped caller.",
		func(client *remote.Client, ctx context.Context) ([]contract.Job, error) {
			var jobs []contract.Job
			err := client.Call(ctx, "/v1/jobs", struct{}{}, &jobs)
			return jobs, err
		}); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.start", "Run a granted installed workflow or CLI profile on a captured worker identity.", startMCPRemoteInstalledWorkflow); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.status", "Retrieve authorized remote workflow status and result metadata by job ID. Fetch artifact bytes through the artifact read capability.",
		func(client *remote.Client, ctx context.Context, request mcpRemoteJobRef) (contract.Job, error) {
			job, err := readMCPRemoteJob(ctx, client, "/v1/job", request)
			if err == nil && job.Result != nil {
				job.Result.Artifacts = nil
				job.Result.Log, job.Result.LogTruncated = boundedMCPResultLog(job.Result.Log, job.Result.LogTruncated)
			}
			return job, err
		}); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.log", "Read the bounded live log of an authorized paired job.",
		func(client *remote.Client, ctx context.Context, request mcpRemoteJobRef) (contract.LiveLogView, error) {
			if !contract.ValidID(request.ID) {
				return contract.LiveLogView{}, errors.New("a bounded job ID is required")
			}
			var log contract.LiveLogView
			err := client.Call(ctx, "/v1/job-log", request, &log)
			return log, err
		}); err != nil {
		return err
	}
	if err := registerMCPRemoteArtifacts(registry, state); err != nil {
		return err
	}
	return registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.cancel", "Request cancellation of an authorized remote workflow job by ID.",
		func(client *remote.Client, ctx context.Context, request mcpRemoteJobRef) (contract.Job, error) {
			return readMCPRemoteJob(ctx, client, "/v1/cancel", request)
		})
}

func startMCPRemoteInstalledWorkflow(client *remote.Client, ctx context.Context, request contract.Submission) (contract.Job, error) {
	if request.Target.Validate() != nil || request.Profile == "" || request.BundleHash != "" || request.ProfileArgvSHA256 != "" || request.Validate() != nil {
		return contract.Job{}, errors.New("an exact worker and installed workflow profile are required")
	}

	return submitMonitoredMCPJob(ctx, client, contract.SubmitRequest{Submission: request})
}

func readMCPRemoteJob(ctx context.Context, client *remote.Client, route string, request mcpRemoteJobRef) (contract.Job, error) {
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
func boundedMCPResultLog(log string, truncated bool) (string, bool) {
	limit := workflowapi.MaxOutputBytes
	if len(log) <= limit {
		return log, truncated
	}
	for !utf8.RuneStart(log[limit]) {
		limit--
	}
	return log[:limit], true
}
