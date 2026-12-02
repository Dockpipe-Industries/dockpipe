package application

import (
	"context"
	"errors"
	"path/filepath"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

func registerMCPRemote(ctx context.Context, registry workflowapi.Capabilities, name, state string) error {
	if !filepath.IsAbs(state) {
		return errors.New("an absolute scoped_remote_state directory is required")
	}

	switch name {
	case "remote":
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
		return registerMCPRemoteCall(registry, state, "dockpipe.desktop.close", "Close a captured remote desktop session.", (*remote.Client).CloseDesktop)
	case "terminal":
		if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.open", "Open a terminal through an explicit remote worker grant.", (*remote.Client).OpenTerminal); err != nil {
			return err
		}
		if err := workflowapi.Register(registry, "dockpipe.terminal.read", "Read bounded remote terminal output from a cursor.",
			func(ctx context.Context, input struct {
				Reference contract.TerminalReference `json:"reference"`
				Cursor    uint64                     `json:"cursor"`
			}) (contract.TerminalView, error) {
				client, err := remotecmd.OpenScopedClient(state)
				if err != nil {
					return contract.TerminalView{}, err
				}
				defer client.HTTP.CloseIdleConnections()
				return client.ReadTerminal(ctx, input.Reference, input.Cursor)
			}); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.input", "Send input to an admitted remote terminal.", (*remote.Client).InputTerminal); err != nil {
			return err
		}
		if err := registerMCPRemoteCall(registry, state, "dockpipe.terminal.pulse", "Renew an admitted remote terminal lease.", (*remote.Client).PulseTerminal); err != nil {
			return err
		}
		return registerMCPRemoteCall(registry, state, "dockpipe.terminal.close", "Close an admitted remote terminal.", (*remote.Client).CloseTerminal)
	default:
		return registerMCPBrowser(ctx, registry, state)
	}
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

type mcpRemoteJobRef struct {
	ID string `json:"id"`
}

func registerMCPRemoteWorkflows(registry workflowapi.Capabilities, state string) error {
	if err := registerMCPRemoteCatalog(registry, state, "dockpipe.remote.workflow.catalog", "List authorized installed workflow profiles and exact worker identities.", (*remote.Client).InstalledWorkflowCatalog); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.start", "Run a granted installed workflow on a captured worker identity.",
		func(client *remote.Client, ctx context.Context, request contract.Submission) (contract.Job, error) {
			if request.Target.Validate() != nil || request.Profile == "" || request.BundleHash != "" || request.Validate() != nil {
				return contract.Job{}, errors.New("an exact worker and installed workflow profile are required")
			}
			var job contract.Job
			err := client.Call(ctx, "/v1/submit", request, &job)
			return job, err
		}); err != nil {
		return err
	}
	if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.status", "Retrieve an authorized remote workflow job by ID.",
		func(client *remote.Client, ctx context.Context, request mcpRemoteJobRef) (contract.Job, error) {
			return readMCPRemoteJob(ctx, client, "/v1/job", request)
		}); err != nil {
		return err
	}
	return registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.cancel", "Request cancellation of an authorized remote workflow job by ID.",
		func(client *remote.Client, ctx context.Context, request mcpRemoteJobRef) (contract.Job, error) {
			return readMCPRemoteJob(ctx, client, "/v1/cancel", request)
		})
}

func readMCPRemoteJob(ctx context.Context, client *remote.Client, route string, request mcpRemoteJobRef) (contract.Job, error) {
	if !contract.ValidID(request.ID) {
		return contract.Job{}, errors.New("a bounded job ID is required")
	}
	var job contract.Job
	err := client.Call(ctx, route, request, &job)
	return job, err
}
