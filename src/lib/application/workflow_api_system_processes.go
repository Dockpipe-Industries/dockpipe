package application

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/telemetry"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const processPageSize = 32

func registerSystemProcesses(registry workflowapi.Capabilities) error {
	if err := workflowapi.Register(registry, "dockpipe.system.processes.list", "Page through the serving host's process inventory.", listLocalProcesses); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.system.processes.inspect",
		"Inspect a serving-host process by its exact sampled PID and start token.", inspectLocalProcess)
}

func registerRemoteSystemProcesses(registry workflowapi.Capabilities, state string) error {
	if err := registerRemoteCall(registry, state, "dockpipe.system.remote.processes.list",
		"Page through an authorized paired host's latest process sample.", listRemoteProcesses); err != nil {
		return err
	}
	return registerRemoteCall(registry, state, "dockpipe.system.remote.processes.inspect",
		"Inspect an exact PID and start token in an authorized paired host sample.", inspectRemoteProcess)
}

func listLocalProcesses(ctx context.Context, input api.ProcessPageRequest) (api.ProcessPage, error) {
	if err := validateProcessPage(input); err != nil {
		return api.ProcessPage{}, err
	}

	processes, truncated, err := (telemetry.NativeCollector{}).Discover(ctx)
	if ctx.Err() != nil {
		return api.ProcessPage{}, ctx.Err()
	}
	state := "live"
	if err != nil {
		state = "incomplete"
	}

	return processPage(processes, input, time.Now().UTC(), state, truncated), nil
}

func listRemoteProcesses(client *remote.Client, ctx context.Context, input api.RemoteProcessPageRequest) (api.ProcessPage, error) {
	if err := validateProcessPage(input.ProcessPageRequest); err != nil {
		return api.ProcessPage{}, err
	}

	sample, err := remoteSystemSnapshot(client, ctx, input.Target)
	if err != nil {
		return api.ProcessPage{}, err
	}
	if sample.State != "live" {
		return processPage(nil, input.ProcessPageRequest, sample.ReceivedAt, sample.State, false), nil
	}
	if sample.Execution == nil {
		return processPage(nil, input.ProcessPageRequest, sample.ReceivedAt, "unavailable", false), nil
	}

	return processPage(sample.Execution.Processes, input.ProcessPageRequest,
		sample.Execution.CapturedAt, sample.State, sample.Execution.Truncated), nil
}

func inspectLocalProcess(ctx context.Context, input telemetry.ProcessIdentity) (telemetry.Process, error) {
	if err := validateProcessIdentity(input); err != nil {
		return telemetry.Process{}, err
	}

	process, err := (telemetry.NativeCollector{}).Inspect(ctx, input.PID)
	if ctx.Err() != nil {
		return telemetry.Process{}, ctx.Err()
	}
	if err != nil || !telemetry.SameProcess(process.ProcessIdentity, input) || !boundedProcess(process) {
		return telemetry.Process{}, processUnavailable()
	}

	return process, nil
}

func inspectRemoteProcess(client *remote.Client, ctx context.Context, input api.RemoteProcessInspectRequest) (telemetry.Process, error) {
	if err := validateProcessIdentity(input.Process); err != nil {
		return telemetry.Process{}, err
	}

	sample, err := remoteSystemSnapshot(client, ctx, input.Target)
	if err != nil {
		return telemetry.Process{}, err
	}
	if sample.State != "live" || sample.Execution == nil {
		return telemetry.Process{}, &api.APIError{Status: http.StatusServiceUnavailable, Message: "paired system sample is unavailable"}
	}
	for _, process := range sample.Execution.Processes {
		if telemetry.SameProcess(process.ProcessIdentity, input.Process) && boundedProcess(process) {
			return process, nil
		}
	}

	return telemetry.Process{}, processUnavailable()
}

func validateProcessPage(input api.ProcessPageRequest) error {
	if input.AfterPID < 0 || input.Limit < 0 || input.Limit > processPageSize {
		return &api.APIError{Status: http.StatusBadRequest, Message: "invalid process page"}
	}
	return nil
}

func validateProcessIdentity(identity telemetry.ProcessIdentity) error {
	if identity.PID <= 0 || identity.StartToken == "" || len(identity.StartToken) > 256 {
		return &api.APIError{Status: http.StatusBadRequest, Message: "a PID and exact process start token are required"}
	}
	return nil
}

func processPage(processes []telemetry.Process, input api.ProcessPageRequest, captured time.Time, state string, truncated bool) api.ProcessPage {
	limit := input.Limit
	if limit == 0 {
		limit = processPageSize
	}
	sort.SliceStable(processes, func(left, right int) bool { return processes[left].PID < processes[right].PID })
	page := api.ProcessPage{Processes: []telemetry.Process{}, State: state, CapturedAt: captured, Truncated: truncated}
	for _, process := range processes {
		if process.PID <= input.AfterPID {
			continue
		}
		if !boundedProcess(process) {
			page.Truncated = true
			continue
		}
		if len(page.Processes) == limit {
			page.NextAfterPID = page.Processes[len(page.Processes)-1].PID
			break
		}
		page.Processes = append(page.Processes, process)
	}

	return page
}

func boundedProcess(process telemetry.Process) bool {
	encoded, err := json.Marshal(process)
	return err == nil && len(encoded) <= 512
}

func processUnavailable() error {
	return &api.APIError{Status: http.StatusNotFound, Message: "the sampled process is unavailable or has changed"}
}
