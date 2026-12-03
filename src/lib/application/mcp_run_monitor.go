package application

import (
	"context"
	"net/http"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type mcpRunMonitor struct {
	service         *workflowapi.Service
	embedded        *remote.LocalWorkflowMonitor
	configuredState string
	profileState    string
}

func registerMCPRunMonitor(registry workflowapi.Capabilities, service *workflowapi.Service, embedded *remote.LocalWorkflowMonitor, configuredState, profileState string) error {
	monitor := mcpRunMonitor{service: service, embedded: embedded, configuredState: configuredState, profileState: profileState}
	if err := workflowapi.Register(registry, "dockpipe.run.monitor", "Read the broker job and exact worker identity for a DockPipe run. Set summary to omit logs and artifact bytes.", monitor.status); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.run.monitor.cancel", "Request cancellation of the broker job for an exact DockPipe run.", monitor.cancel); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.run.monitor.log", "Read bounded live output from the DockPipe run's broker.", monitor.log)
}

func (monitor mcpRunMonitor) status(ctx context.Context, input api.MonitorRunRequest) (contract.Job, error) {
	if input.Summary {
		if retained, found := monitor.service.RetainedMonitorSummary(input.RunID); found {
			return retained, nil
		}
	}
	job, err := callMCPRunMonitor[contract.Job](ctx, monitor, "/v1/job", api.RunRequest{RunID: input.RunID})
	if err != nil || !input.Summary || job.Result == nil {
		return job, err
	}

	return workflowapi.MonitorSummary(job), nil
}

func (monitor mcpRunMonitor) cancel(ctx context.Context, input api.RunRequest) (contract.Job, error) {
	return callMCPRunMonitor[contract.Job](ctx, monitor, "/v1/cancel", input)
}

func (monitor mcpRunMonitor) log(ctx context.Context, input api.RunRequest) (contract.LiveLogView, error) {
	return callMCPRunMonitor[contract.LiveLogView](ctx, monitor, "/v1/job-log", input)
}

func callMCPRunMonitor[Output any](ctx context.Context, monitor mcpRunMonitor, route string, input api.RunRequest) (Output, error) {
	var result Output
	if !contract.ValidID(input.RunID) {
		return result, &api.APIError{Status: http.StatusBadRequest, Message: "a bounded run ID is required"}
	}

	var client *remote.Client
	if fingerprint, paired := monitor.service.PairedProfileBroker(input.RunID); paired {
		scoped, err := openMCPPairedProfileBroker(monitor.profileState, fingerprint)
		if err != nil {
			return result, err
		}
		defer scoped.HTTP.CloseIdleConnections()
		client = scoped
	} else if monitor.configuredState != "" && monitor.service.UsesConfiguredWorker(input.RunID) {
		configured, err := remotecmd.OpenScopedClient(monitor.configuredState)
		if err != nil {
			return result, err
		}
		defer configured.HTTP.CloseIdleConnections()
		client = configured
	} else if monitor.embedded != nil {
		client = monitor.embedded.Client
	} else {
		return result, &api.APIError{Status: http.StatusNotFound, Message: "run not found"}
	}
	err := client.Call(ctx, route, mcpRemoteJobRef{ID: input.RunID}, &result)
	return result, err
}
