package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

type MonitorRunRequest struct {
	RunID   string `json:"run_id" jsonschema:"Exact Dockpipe run ID"`
	Summary bool   `json:"summary,omitempty" jsonschema:"Omit terminal logs and artifact bytes while retaining job and result metadata"`
}

func (client *Client) MonitorRun(ctx context.Context, id string) (contract.Job, error) {
	return client.monitorRun(ctx, MonitorRunRequest{RunID: id})
}

// MonitorRunSummary reads broker metadata without transferring logs or artifact
// bytes to the caller. Output and artifacts are available from their own methods.
func (client *Client) MonitorRunSummary(ctx context.Context, id string) (contract.Job, error) {
	return client.monitorRun(ctx, MonitorRunRequest{RunID: id, Summary: true})
}

func (client *Client) monitorRun(ctx context.Context, input MonitorRunRequest) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.run.monitor", input, &job)
	return job, err
}

func (client *Client) MonitorRunLog(ctx context.Context, id string) (contract.LiveLogView, error) {
	var log contract.LiveLogView
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.run.monitor.log", RunRequest{RunID: id}, &log)
	return log, err
}

func (client *Client) CancelMonitoredRun(ctx context.Context, id string) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.run.monitor.cancel", RunRequest{RunID: id}, &job)
	return job, err
}
