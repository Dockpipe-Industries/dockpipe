//go:build linux

package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain/workflowdocument"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPSubmittedWorkflowLifecycle(t *testing.T) {
	const callerToken = "fixture-caller-token-000000000000000"
	const operatorToken = "fixture-operator-token-000000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)

	ctx, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()

	workspace := t.TempDir()
	runStore := filepath.Join(t.TempDir(), "owner-state")
	args := []string{"--workdir", workspace, "--allow-submitted-workflows", "--allow-cli-invocations", "--run-store", runStore}
	base, shutdown := startWorkflowMCPTestServer(t, ctx, args...)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := connectWorkflowMCP(t, ctx, base, callerToken)
	defer session.Close()

	help := callWorkflowMCP[api.CommandHelp](t, ctx, session, "dockpipe.cli.commands", struct{}{})
	if len(help.Sections) < 2 {
		t.Fatalf("existing public CLI help was not available through MCP: %+v", help)
	}
	command := callWorkflowMCP[api.Validation](t, ctx, session, "dockpipe.cli.prepare", api.CommandRequest{Arguments: []string{"get", "workdir"}})
	reviewCommand, err := operator.Revision(ctx, command.RevisionID)
	if err != nil || reviewCommand.Command == nil || len(reviewCommand.Command.Arguments) != 2 || reviewCommand.Command.Arguments[0] != "get" {
		t.Fatalf("command revision readback: %+v, %v", reviewCommand, err)
	}

	const draft = `# retain this operator note
name: draft
steps:
  - id: first
    kind: host
    cmd: |
      printf 'first\n'
      printf 'reviewed report' > "$DOCKPIPE_ARTIFACT_ROOT/report.txt"
      printf 'private file' > "$DOCKPIPE_ARTIFACT_ROOT/private.txt"
  - id: second
    kind: host
    cmd: printf 'second\n'
`
	authoring := workflowdocument.WorkflowDocumentRequest{
		Source: draft,
		Edits: []workflowdocument.WorkflowDocumentEdit{{
			Operation: "set", Path: []string{"name"}, Value: json.RawMessage(`"submitted"`),
		}},
	}
	document := callWorkflowMCP[workflowdocument.WorkflowDocumentResult](t, ctx, session, "dockpipe.workflow.document.edit", authoring)
	if !strings.Contains(document.Source, "# retain this operator note") || !strings.Contains(document.Source, "name: submitted") {
		t.Fatalf("the document edit lost the comment or name: %q", document.Source)
	}
	sdkDocument, err := caller.EditWorkflowDocument(ctx, authoring)
	if err != nil || sdkDocument == nil || !reflect.DeepEqual(*sdkDocument, document) {
		t.Fatalf("REST and MCP document results differed: %+v, %v", sdkDocument, err)
	}
	_, err = caller.EditWorkflowDocument(ctx, workflowdocument.WorkflowDocumentRequest{Source: "value: .inf\n"})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	accepted := callWorkflowMCP[api.Validation](t, ctx, session, "dockpipe.workflow.validate", api.ValidateRequest{YAML: document.Source, Artifacts: []string{"report.txt"}})
	plan := callWorkflowMCP[api.WorkflowPlan](t, ctx, session, "dockpipe.workflow.plan", api.RevisionRequest{RevisionID: accepted.RevisionID})
	expectedSteps := []api.WorkflowPlanStep{
		{Position: 1, ID: "first", Name: "first", Kind: "host"},
		{Position: 2, ID: "second", Name: "second", Kind: "host"},
	}
	if plan.Name != "submitted" || plan.Digest != accepted.Digest || plan.RevisionID != accepted.RevisionID ||
		plan.Worker.Fingerprint == "" || !reflect.DeepEqual(plan.Steps, expectedSteps) ||
		!reflect.DeepEqual(plan.Artifacts, []string{"report.txt"}) {
		t.Fatalf("unexpected workflow plan: %+v", plan)
	}
	operatorPlan, err := operator.WorkflowPlan(ctx, accepted.RevisionID)
	if err != nil || !reflect.DeepEqual(operatorPlan, plan) {
		t.Fatalf("REST and MCP plan results differed: %+v, %v", operatorPlan, err)
	}
	_, err = caller.WorkflowPlan(ctx, command.RevisionID)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	_, err = caller.WorkflowPlan(ctx, "missing-revision")
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
	runs, err := caller.List(ctx)
	if err != nil || len(runs.Runs) != 0 {
		t.Fatalf("editing or planning created a run: %+v, %v", runs, err)
	}
	reviewed, err := operator.Revision(ctx, accepted.RevisionID)
	if err != nil || reviewed.YAML != document.Source || reviewed.Worker != plan.Worker || reviewed.Digest != accepted.Digest ||
		!reflect.DeepEqual(reviewed.Artifacts, plan.Artifacts) {
		t.Fatalf("operator read a different revision: %+v, %v", reviewed, err)
	}
	clientRevision := callWorkflowMCP[api.Revision](t, ctx, session, "dockpipe.workflow.revision.get", api.RevisionRequest{RevisionID: reviewed.ID})
	if !reflect.DeepEqual(clientRevision, reviewed) {
		t.Fatalf("MCP revision differs from REST: %+v", clientRevision)
	}
	_, err = operator.Approve(ctx, api.ApprovalRequest{RevisionID: reviewed.ID})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	approved, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: reviewed.ID, Digest: reviewed.Digest})
	if err != nil || approved.ID == "" || approved.ExpiresAt.IsZero() {
		t.Fatalf("operator approval: %+v, %v", approved, err)
	}

	const cancellable = `name: cancellable
steps:
  - kind: host
    cmd: |
      printf ready > running
      sleep 20
      touch unexpected
`
	pending, err := caller.Validate(ctx, api.ValidateRequest{YAML: cancellable})
	if err != nil || pending.RevisionID == "" || pending.RevisionID == reviewed.ID {
		t.Fatalf("expected a distinct revision: %+v, %v", pending, err)
	}
	request := api.StartRequest{RevisionID: reviewed.ID, Target: "local", ApprovalID: approved.ID, IdempotencyKey: "complete"}
	wrongRevision := request
	wrongRevision.RevisionID = pending.RevisionID
	_, err = caller.Start(ctx, wrongRevision)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	changedArtifacts, err := caller.Validate(ctx, api.ValidateRequest{YAML: document.Source, Artifacts: []string{"private.txt"}})
	if err != nil || changedArtifacts.RevisionID == "" || changedArtifacts.Digest == reviewed.Digest {
		t.Fatalf("changing the artifact selection did not create its own revision: %+v, %v", changedArtifacts, err)
	}
	wrongRevision.RevisionID = changedArtifacts.RevisionID
	_, err = caller.Start(ctx, wrongRevision)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	unsafe, err := caller.Validate(ctx, api.ValidateRequest{YAML: document.Source, Artifacts: []string{"../report.txt"}})
	if err != nil || unsafe.RevisionID != "" || len(unsafe.Diagnostics) == 0 {
		t.Fatalf("unsafe artifact selection was accepted: %+v, %v", unsafe, err)
	}

	started := callWorkflowMCP[api.Run](t, ctx, session, "dockpipe.workflow.run", request)
	completed := waitMCPRun(t, ctx, caller, started.ID)
	if completed.Status != "succeeded" || completed.Output != "first\nsecond\n" ||
		completed.FinishedAt == nil || completed.FinishedAt.Before(completed.StartedAt) {
		t.Fatalf("multi-step workflow did not complete: %+v", completed)
	}

	approvalRequest := api.ApprovalRequest{RevisionID: pending.RevisionID, Digest: pending.Digest}
	next, err := operator.Approve(ctx, approvalRequest)
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := operator.RevokeApproval(ctx, next.ID)
	if err != nil || !revoked.Revoked {
		t.Fatalf("approval revocation: %+v, %v", revoked, err)
	}
	request = api.StartRequest{RevisionID: pending.RevisionID, Target: "local", ApprovalID: next.ID, IdempotencyKey: "cancel"}
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	next, err = operator.Approve(ctx, approvalRequest)
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = next.ID
	running := callWorkflowMCP[api.Run](t, ctx, session, "dockpipe.workflow.run", request)
	eventRequest := api.RunEventsRequest{RunID: running.ID}
	acceptedEvents := callWorkflowMCP[api.RunEventsPage](t, ctx, session, "dockpipe.run.events", eventRequest)
	if acceptedEvents.Terminal || acceptedEvents.NextAfter != 1 || len(acceptedEvents.Events) != 1 ||
		acceptedEvents.Events[0].Type != "accepted" || acceptedEvents.RevisionID != running.RevisionID {
		t.Fatalf("unexpected acceptance events: %+v", acceptedEvents)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}

	waitMCPStepStart(t, ctx, filepath.Join(workspace, "running"))
	other := connectWorkflowMCP(t, ctx, base, callerToken)
	defer other.Close()
	manifest := callWorkflowMCP[struct{ Result []api.RemoteArtifact }](t, ctx, other, "dockpipe.run.artifacts.list", api.RemoteJobReference{ID: completed.ID}).Result
	if len(manifest) != 1 || manifest[0].Path != "report.txt" || manifest[0].Size != len("reviewed report") {
		t.Fatalf("artifact manifest after reconnect: %+v", manifest)
	}
	chunk, err := caller.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: completed.ID, Path: "report.txt"})
	if err != nil || string(chunk.Data) != "reviewed report" || !chunk.Done {
		t.Fatalf("read approved artifact: %+v, %v", chunk, err)
	}
	_, err = caller.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: completed.ID, Path: "private.txt"})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
	list := callWorkflowMCP[api.RunList](t, ctx, other, "dockpipe.run.list", struct{}{})
	if len(list.Runs) != 2 || list.Runs[0].ID != running.ID || list.Runs[0].Status != "running" || list.Runs[1].Output != "" {
		t.Fatalf("unexpected run summaries: %+v", list)
	}
	cancelling := callWorkflowMCP[api.Run](t, ctx, other, "dockpipe.run.cancel", api.RunRequest{RunID: running.ID})
	if !cancelling.CancelRequested {
		t.Fatalf("cancel request was not recorded: %+v", cancelling)
	}

	if _, err := caller.Cancel(ctx, running.ID); err != nil {
		t.Fatal(err)
	}
	cancelled := waitMCPRun(t, ctx, caller, running.ID)
	if cancelled.Status != "cancelled" || !cancelled.CancelRequested || cancelled.FinishedAt == nil {
		t.Fatalf("run did not report terminal cancellation: %+v", cancelled)
	}
	cancelledJob, err := caller.MonitorRunSummary(ctx, cancelled.ID)
	if err != nil || cancelledJob.Status != "cancelled" || !cancelledJob.CancelRequested {
		t.Fatalf("signed monitor did not record cancellation: %+v, %v", cancelledJob, err)
	}
	eventRequest.After = acceptedEvents.NextAfter
	remaining := callWorkflowMCP[api.RunEventsPage](t, ctx, other, "dockpipe.run.events", eventRequest)
	if !remaining.Terminal || remaining.NextAfter != 3 || len(remaining.Events) != 2 ||
		remaining.Events[0].Type != "cancellation_requested" || remaining.Events[0].Sequence != 2 ||
		remaining.Events[1].Type != "finished" || remaining.Events[1].Sequence != 3 ||
		remaining.Events[1].Status != "cancelled" || remaining.Events[1].At.Before(remaining.Events[0].At) {
		t.Fatalf("resumed client did not see the ordered cancellation and finish: %+v", remaining)
	}
	direct, err := caller.ReadRunEvents(ctx, eventRequest)
	if err != nil || !reflect.DeepEqual(direct, remaining) {
		t.Fatalf("REST and MCP disagree about run events: %+v, %v", direct, err)
	}
	_, err = operator.ReadRunEvents(ctx, eventRequest)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)
	_, err = caller.ReadRunEvents(ctx, api.RunEventsRequest{RunID: running.ID, After: remaining.NextAfter + 1})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	if _, err := os.Stat(filepath.Join(workspace, "unexpected")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled workflow reached its final command, stat: %v", err)
	}

	shutdown()
	orphan := filepath.Join(runStore, "workflow-artifacts", "interrupted-publication.json")
	if err := os.WriteFile(orphan, []byte(`{"report.txt":"b3JwaGFu"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	orphanMonitor := filepath.Join(runStore, "workflow-monitors", "interrupted-publication.json")
	if err := os.WriteFile(orphanMonitor, []byte(`{"status":"success"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	restarted, _ := startWorkflowMCPTestServer(t, ctx, args...)
	reconnected := connectWorkflowMCP(t, ctx, restarted, callerToken)
	defer reconnected.Close()

	restored := callWorkflowMCP[api.Run](t, ctx, reconnected, "dockpipe.run.get", api.RunRequest{RunID: completed.ID})
	if restored.Status != "succeeded" || restored.Output != completed.Output {
		t.Fatalf("completed result did not survive restart: %+v", restored)
	}
	restored = callWorkflowMCP[api.Run](t, ctx, reconnected, "dockpipe.run.get", api.RunRequest{RunID: cancelled.ID})
	if restored.Status != "cancelled" || !restored.CancelRequested {
		t.Fatalf("cancelled result did not survive restart: %+v", restored)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uncommitted artifact file was not swept on restore: %v", err)
	}
	if _, err := os.Stat(orphanMonitor); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uncommitted monitor file was not swept on restore: %v", err)
	}
	restoredManifest := callWorkflowMCP[struct{ Result []api.RemoteArtifact }](t, ctx, reconnected, "dockpipe.run.artifacts.list", api.RemoteJobReference{ID: completed.ID}).Result
	if !reflect.DeepEqual(restoredManifest, manifest) {
		t.Fatalf("artifact manifest changed on restart: %+v", restoredManifest)
	}
	restartedSDK := api.NewClient(restarted, callerToken, nil)
	restoredJob, err := restartedSDK.MonitorRunSummary(ctx, cancelled.ID)
	if err != nil || !reflect.DeepEqual(restoredJob, cancelledJob) {
		t.Fatalf("signed cancellation summary changed after restart: %+v, %v", restoredJob, err)
	}
	restoredEvents, err := restartedSDK.ReadRunEvents(ctx, eventRequest)
	if err != nil || !reflect.DeepEqual(restoredEvents, remaining) {
		t.Fatalf("event cursor or history changed after restart: %+v, %v", restoredEvents, err)
	}
	empty, err := restartedSDK.ReadRunEvents(ctx, api.RunEventsRequest{RunID: running.ID, After: remaining.NextAfter})
	if err != nil || !empty.Terminal || empty.NextAfter != remaining.NextAfter || len(empty.Events) != 0 {
		t.Fatalf("consuming the terminal cursor replayed events: %+v, %v", empty, err)
	}
	restoredChunk, err := restartedSDK.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: completed.ID, Path: "report.txt"})
	if err != nil || !reflect.DeepEqual(restoredChunk, chunk) {
		t.Fatalf("artifact bytes changed on restart: %+v, %v", restoredChunk, err)
	}
	retainedPath := filepath.Join(runStore, "workflow-artifacts", completed.ID+".json")
	if err := os.WriteFile(retainedPath, []byte(`{"report.txt":"Y2hhbmdlZA=="}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = restartedSDK.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: completed.ID, Path: "report.txt"})
	requireWorkflowHTTPStatus(t, err, http.StatusServiceUnavailable)
}

func waitMCPRun(t *testing.T, ctx context.Context, client *api.Client, id string) api.Run {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		run, err := client.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != "running" {
			return run
		}

		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
}

func waitMCPStepStart(t *testing.T, ctx context.Context, path string) {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		if _, err := os.Stat(path); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}

		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
}
