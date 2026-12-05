package workflowapi

import (
	"context"
	"net/http"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/telemetry"
)

type ProcessPageRequest struct {
	AfterPID int `json:"after_pid,omitempty" jsonschema:"Return live processes after this numeric PID"`
	Limit    int `json:"limit,omitempty" jsonschema:"Page size from 1 to 32; defaults to 32"`
}

type ProcessPage struct {
	Processes    []telemetry.Process `json:"processes"`
	NextAfterPID int                 `json:"next_after_pid,omitempty"`
	CapturedAt   time.Time           `json:"captured_at"`
	State        string              `json:"state"`
	Truncated    bool                `json:"truncated,omitempty"`
}

type RemoteProcessPageRequest struct {
	ProcessPageRequest
	Target contract.MonitoringRequest `json:"target"`
}

type RemoteProcessInspectRequest struct {
	Target  contract.MonitoringRequest `json:"target"`
	Process telemetry.ProcessIdentity  `json:"process"`
}

func (client *Client) SystemProcesses(ctx context.Context, input ProcessPageRequest) (ProcessPage, error) {
	var page ProcessPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.system.processes.list", input, &page)
	return page, err
}

func (client *Client) InspectSystemProcess(ctx context.Context, input telemetry.ProcessIdentity) (telemetry.Process, error) {
	var process telemetry.Process
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.system.processes.inspect", input, &process)
	return process, err
}

func (client *Client) RemoteSystemProcesses(ctx context.Context, input RemoteProcessPageRequest) (ProcessPage, error) {
	var page ProcessPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.system.remote.processes.list", input, &page)
	return page, err
}

func (client *Client) InspectRemoteSystemProcess(ctx context.Context, input RemoteProcessInspectRequest) (telemetry.Process, error) {
	var process telemetry.Process
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.system.remote.processes.inspect", input, &process)
	return process, err
}
