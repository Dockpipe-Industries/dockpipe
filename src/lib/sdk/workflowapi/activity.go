package workflowapi

import (
	"context"
	"net/http"
	"time"

	"dockpipe/src/lib/domain/telemetry"
)

type ActivityRequest struct {
	After string `json:"after,omitempty" jsonschema:"Return records after this execution ID"`
	Limit int    `json:"limit,omitempty" jsonschema:"Number of records from 1 to 20; defaults to 20"`
}

type ActivityPage struct {
	Executions []ExecutionActivity `json:"executions"`
	NextAfter  string              `json:"next_after,omitempty"`
	Truncated  bool                `json:"truncated"`
}

type ExecutionActivityRequest struct {
	ID         string `json:"id" jsonschema:"Exact execution ID returned by Activity"`
	EventLimit int    `json:"event_limit,omitempty" jsonschema:"Number of recent operation summaries from 1 to 32; defaults to 32"`
}

type ExecutionActivity struct {
	ID              string                       `json:"id"`
	ParentID        string                       `json:"parent_id,omitempty"`
	Workflow        string                       `json:"workflow,omitempty"`
	WorkflowRun     string                       `json:"workflow_run,omitempty"`
	Task            string                       `json:"task,omitempty"`
	Runtime         string                       `json:"runtime"`
	State           string                       `json:"state"`
	StartedAt       time.Time                    `json:"started_at"`
	FinishedAt      *time.Time                   `json:"finished_at,omitempty"`
	DurationMS      *int64                       `json:"duration_ms,omitempty"`
	ExitCode        *int                         `json:"exit_code,omitempty"`
	Reason          string                       `json:"reason,omitempty"`
	LogNotice       string                       `json:"log_notice,omitempty"`
	OperationEvents []telemetry.OperationSummary `json:"operation_events,omitempty"`
}

func (client *Client) Activity(ctx context.Context, request ActivityRequest) (ActivityPage, error) {
	var page ActivityPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.activity.list", request, &page)
	return page, err
}

func (client *Client) InspectActivity(ctx context.Context, request ExecutionActivityRequest) (ExecutionActivity, error) {
	var result ExecutionActivity
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.activity.inspect", request, &result)
	return result, err
}
