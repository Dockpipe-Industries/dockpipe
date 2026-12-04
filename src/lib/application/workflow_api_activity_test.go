//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/runscmd"
	activityrecord "dockpipe/src/lib/domain/telemetry"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/operationrecord"
	"dockpipe/src/lib/infrastructure/telemetry"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTActivityMatchesDesktopExecutionHistory(t *testing.T) {
	const token = "fixture-activity-caller-00000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-activity-operator-000000000000")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()

	workspace := t.TempDir()
	history, err := infrastructure.ExecutionHistoryDir(workspace)
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(history, "fixture-events.jsonl")
	for _, status := range []string{"start", "done"} {
		event := operationrecord.OperationEvent{Schema: operationrecord.OperationEventSchemaV1, Unit: "step.fixture",
			Status: status, Timestamp: "2026-01-01T00:00:00Z", Message: "private fixture output"}
		if err := operationrecord.AppendOperationEvent(log, event); err != nil {
			t.Fatal(err)
		}
	}
	finished := time.Now().UTC()
	code := 0
	store := telemetry.Store{Directory: history}
	newer := telemetry.Execution{ID: "fixture-newer", Runtime: "host", State: "succeeded", Machine: "local",
		Workflow: "test", StartedAt: finished.Add(-time.Second), FinishedAt: &finished, ExitCode: &code, Log: log}
	older := newer
	older.ID, older.StartedAt, older.Log = "fixture-older", finished.Add(-2*time.Second), filepath.Join(t.TempDir(), "external.jsonl")
	if err := operationrecord.AppendOperationEvent(older.Log, operationrecord.OperationEvent{
		Schema: operationrecord.OperationEventSchemaV1, Unit: "external.fixture", Status: "done", Timestamp: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	for _, execution := range []telemetry.Execution{newer, older} {
		if err := store.Record(execution); err != nil {
			t.Fatal(err)
		}
	}

	output, err := captureStdout(t, func() error {
		return runscmd.Run([]string{"observe", "--workdir", workspace, "--execution", newer.ID, "--json"})
	})
	var cli telemetry.Snapshot
	if err != nil || json.Unmarshal([]byte(output), &cli) != nil ||
		len(cli.Executions) != 2 || len(cli.Executions[0].OperationEvents) != 2 {
		t.Fatalf("desktop observation fixture failed: %v", err)
	}

	cfg := writeWorkflowAPICapabilitiesFixture(t, workspace)
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", cfg)
	sdk := api.NewClient(base, token, nil)
	session := api.NewClient(base, token, nil)

	first := callWorkflowCapability[api.ActivityPage](t, ctx, session, "dockpipe.activity.list", api.ActivityRequest{Limit: 1})
	if len(first.Executions) != 1 || first.Executions[0].ID != newer.ID || first.NextAfter != newer.ID {
		t.Fatalf("REST activity returned the wrong page: %+v", first)
	}
	second, err := sdk.Activity(ctx, api.ActivityRequest{After: first.NextAfter})
	if err != nil || len(second.Executions) != 1 || second.Executions[0].ID != older.ID || second.NextAfter != "" {
		t.Fatalf("REST activity did not resume the REST capability cursor: %+v, %v", second, err)
	}
	request := api.ExecutionActivityRequest{ID: newer.ID, EventLimit: 1}
	detail, err := sdk.InspectActivity(ctx, request)
	if err != nil || !reflect.DeepEqual(detail.OperationEvents, cli.Executions[0].OperationEvents[1:]) ||
		detail.State != cli.Executions[0].State || detail.ExitCode == nil || *detail.ExitCode != code {
		t.Fatalf("REST activity disagrees with the desktop CLI record: %+v, %v", detail, err)
	}
	fromCapability := callWorkflowCapability[json.RawMessage](t, ctx, session, "dockpipe.activity.inspect", request)
	var decoded api.ExecutionActivity
	if err := json.Unmarshal(fromCapability, &decoded); err != nil || !reflect.DeepEqual(decoded, detail) ||
		strings.Contains(string(fromCapability), "private fixture output") || strings.Contains(string(fromCapability), workspace) {
		t.Fatalf("REST activity changed or exposed private data: %s", fromCapability)
	}

	scoped, err := sdk.InspectActivity(ctx, api.ExecutionActivityRequest{ID: older.ID})
	if err != nil || len(scoped.OperationEvents) != 0 || scoped.LogNotice != "Operation log unavailable." {
		t.Fatalf("activity read an out-of-workspace operation log: %+v, %v", scoped, err)
	}
	_, err = sdk.Activity(ctx, api.ActivityRequest{After: "evicted-id"})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	_, err = api.NewClient(base, "", nil).InspectActivity(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)
}

func TestRESTActivityKeepsCompletedExecutionVisible(t *testing.T) {
	startedAt := time.Now().UTC()
	record := activityrecord.Execution{
		ID: "fixture-retained-execution", Runtime: "host", State: "running",
		Workflow: strings.Repeat("a", 880), StartedAt: startedAt,
	}
	if _, visible := projectActivity(record); !visible {
		t.Fatal("running execution should be listed")
	}

	finishedAt := startedAt.Add(time.Second)
	exitCode := 2
	record.State = "failed"
	record.FinishedAt = &finishedAt
	durationMS := int64(1000)
	record.DurationMS = &durationMS
	record.ExitCode = &exitCode
	record.Reason = "the fixture command exited with a nonzero status"

	result, visible := projectActivity(record)
	if !visible || result.ExitCode == nil || *result.ExitCode != exitCode || result.Reason != record.Reason {
		t.Fatalf("completion changed the visibility of the execution: %+v", result)
	}
}
