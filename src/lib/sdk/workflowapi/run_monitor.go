package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

func (client *Client) MonitorRun(ctx context.Context, id string) (contract.Job, error) {
	var job contract.Job
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.run.monitor", RunRequest{RunID: id}, &job)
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
