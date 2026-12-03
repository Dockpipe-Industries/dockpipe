package application

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/telemetry"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/operationrecord"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const activityPageSize = 20
const activityEventLimit = 32

func registerMCPActivity(registry workflowapi.Capabilities, workspace string) error {
	err := workflowapi.Register(registry, "dockpipe.activity.list", "Page through the serving workspace's recent execution activity.",
		func(ctx context.Context, request api.ActivityRequest) (api.ActivityPage, error) {
			return listMCPActivity(ctx, workspace, request)
		})
	if err != nil {
		return err
	}

	return workflowapi.Register(registry, "dockpipe.activity.inspect", "Read an exact execution and its sanitized recent operation summaries.",
		func(ctx context.Context, request api.ExecutionActivityRequest) (api.ExecutionActivity, error) {
			return inspectMCPActivity(ctx, workspace, request)
		})
}

func listMCPActivity(ctx context.Context, workspace string, request api.ActivityRequest) (api.ActivityPage, error) {
	if request.Limit < 0 || request.Limit > activityPageSize || request.After != "" && !contract.ValidID(request.After) {
		return api.ActivityPage{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid execution activity page"}
	}
	if request.Limit == 0 {
		request.Limit = activityPageSize
	}

	snapshot, err := infrastructure.ReadExecutionSnapshot(ctx, workspace, false, false)
	if err != nil {
		return api.ActivityPage{}, err
	}
	executions := snapshot.Executions
	if request.After != "" {
		index := slices.IndexFunc(executions, func(record telemetry.Execution) bool {
			return record.ID == request.After
		})
		if index < 0 {
			return api.ActivityPage{}, &api.APIError{Status: http.StatusConflict, Message: "activity cursor expired; refresh execution activity"}
		}
		executions = executions[index+1:]
	}

	page := api.ActivityPage{Executions: []api.ExecutionActivity{}, Truncated: snapshot.Truncated}
	for _, record := range executions {
		projected, visible := projectMCPActivity(record)
		if !visible {
			continue
		}
		if len(page.Executions) == request.Limit {
			page.NextAfter = page.Executions[len(page.Executions)-1].ID
			break
		}
		page.Executions = append(page.Executions, projected)
	}

	return page, nil
}

func inspectMCPActivity(ctx context.Context, workspace string, request api.ExecutionActivityRequest) (api.ExecutionActivity, error) {
	if !contract.ValidID(request.ID) || request.EventLimit < 0 || request.EventLimit > activityEventLimit {
		return api.ExecutionActivity{}, &api.APIError{Status: http.StatusBadRequest, Message: "an exact execution ID and bounded event limit are required"}
	}
	if request.EventLimit == 0 {
		request.EventLimit = activityEventLimit
	}

	snapshot, err := infrastructure.ReadExecutionSnapshot(ctx, workspace, false, false)
	if err != nil {
		return api.ExecutionActivity{}, err
	}
	for _, record := range snapshot.Executions {
		if record.ID != request.ID {
			continue
		}
		projected, visible := projectMCPActivity(record)
		if !visible {
			break
		}
		if record.Log != "" {
			events, err := operationrecord.ReadScopedOperationSummaries(workspace, record.Log)
			if err != nil {
				projected.LogNotice = "Operation log unavailable."
			} else {
				projected.OperationEvents = events[max(0, len(events)-request.EventLimit):]
				projected.LogNotice = "Shared workflow operation log; free-form output is omitted."
			}
		}

		return projected, ctx.Err()
	}

	return api.ExecutionActivity{}, &api.APIError{Status: http.StatusNotFound, Message: "execution activity not found"}
}

func projectMCPActivity(record telemetry.Execution) (api.ExecutionActivity, bool) {
	result := api.ExecutionActivity{
		ID: record.ID, ParentID: record.ParentID, Workflow: record.Workflow, WorkflowRun: record.WorkflowRun,
		Task: record.Task, Runtime: record.Runtime, State: record.State, StartedAt: record.StartedAt,
		FinishedAt: record.FinishedAt, DurationMS: record.DurationMS, ExitCode: record.ExitCode, Reason: record.Reason,
	}
	encoded, err := json.Marshal(result)
	return result, err == nil && len(encoded) <= 1024 && contract.ValidID(record.ID)
}
