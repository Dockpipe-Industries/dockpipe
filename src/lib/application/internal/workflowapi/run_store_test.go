package workflowapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRunStoreRestoresResultsAndDeduplication(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	workspace := t.TempDir()
	var executions atomic.Int32
	execute := func(_ context.Context, revision api.Revision, _ string) api.Run {
		executions.Add(1)
		return api.Run{Status: "succeeded", Output: revision.YAML}
	}
	store, service := openWorkflowTestStore(t, root, workspace, execute)
	if duplicate, err := OpenRunStore(root, workspace, ""); err == nil {
		duplicate.Close()
		t.Fatal("a second process could take ownership of the same state directory")
	}

	validation := service.Validate(api.ValidateRequest{YAML: "some workflow", Artifacts: []string{"results/report.txt"}})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: validation.RevisionID, Digest: validation.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	unspent := service.Validate(api.ValidateRequest{YAML: "another workflow"})
	unspentApproval, failure := service.Approve(api.ApprovalRequest{RevisionID: unspent.RevisionID, Digest: unspent.Digest})
	if failure != nil {
		t.Fatal(failure)
	}

	request := api.StartRequest{RevisionID: validation.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "run-request"}
	started, failure := service.Start(request)
	if failure != nil {
		t.Fatal(failure)
	}
	service.Wait()
	store.Close()

	store, service = openWorkflowTestStore(t, root, workspace, execute)
	defer store.Close()
	revision, failure := service.Revision(validation.RevisionID)
	if failure != nil || revision.YAML != "some workflow" || !slices.Equal(revision.Artifacts, []string{"results/report.txt"}) {
		t.Fatalf("expected retained revision, got %+v, %v", revision, failure)
	}
	result, failure := service.Get(started.ID)
	if failure != nil || result.Status != "succeeded" || result.Output != "some workflow" {
		t.Fatalf("expected retained result, got %+v, %v", result, failure)
	}
	consumed, failure := service.ApprovalStatus(validation.RevisionID)
	if failure != nil || consumed.Status != "consumed" || consumed.RunID != started.ID {
		t.Fatalf("expected retained consumption, got %+v, %v", consumed, failure)
	}
	pending, failure := service.ApprovalStatus(unspent.RevisionID)
	if failure != nil || pending.Status != "pending" || !pending.ExpiresAt.IsZero() {
		t.Fatalf("expected outstanding approval to require review again, got %+v, %v", pending, failure)
	}

	paths, _, failure := service.ArtifactResult(started.ID)
	if failure != nil || !slices.Equal(paths, revision.Artifacts) {
		t.Fatalf("expected retained artifact selection, got %v, %v", paths, failure)
	}

	retried, failure := service.Start(request)
	if failure != nil || retried.ID != started.ID || executions.Load() != 1 {
		t.Fatalf("restart duplicated work: %+v, %v, executions %d", retried, failure, executions.Load())
	}
	request.ApprovalID = unspentApproval.ID
	request.RevisionID = unspent.RevisionID
	request.IdempotencyKey = "unspent"
	if _, failure := service.Start(request); failure == nil || failure.Status != http.StatusForbidden {
		t.Fatalf("an unspent approval survived restart: %v", failure)
	}
}

func TestRunStoreMarksActiveRecordInterruptedAndRefusesOtherWorkspace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	workspace := t.TempDir()
	store, err := OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	start := api.StartRequest{RevisionID: "803e353d15ea6485c6af59a083fd7fa4edb595674cd1906ef22beef1595afeda", Target: "local", ApprovalID: "consumed", IdempotencyKey: "lost-reply"}
	state := savedWorkflowState{
		Version: runStoreVersion, Scope: store.scope,
		Runs: []savedRun{{
			Run: api.Run{ID: "previous", RevisionID: start.RevisionID, Status: "running", StartedAt: time.Now()},
			Key: start.IdempotencyKey, RequestFingerprint: startFingerprint(start),
		}},
	}
	if err := infrastructure.WritePrivateJSON(store.path, state); err != nil {
		t.Fatal(err)
	}
	store.Close()

	otherWorkspace, err := OpenRunStore(root, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	otherService := NewService(context.Background(), "", nil, nil, nil)
	restoreErr := otherService.RestoreState(otherWorkspace)
	otherWorkspace.Close()
	if restoreErr == nil {
		t.Fatal("workflow state opened under an unrelated workspace")
	}

	var executions atomic.Int32
	store, service := openWorkflowTestStore(t, root, workspace, func(context.Context, api.Revision, string) api.Run {
		executions.Add(1)
		return api.Run{}
	})
	defer store.Close()
	restored, failure := service.Start(start)
	if failure != nil || restored.ID != "previous" || restored.Status != "interrupted" ||
		restored.FinishedAt == nil || restored.FailureReason == "" || executions.Load() != 0 {
		t.Fatalf("unknown outcome was replayed or misreported: %+v, %v", restored, failure)
	}
	events, failure := service.RunEvents(api.RunEventsRequest{RunID: restored.ID, After: 1})
	if failure != nil || !events.Terminal || events.NextAfter != 2 || len(events.Events) != 1 || events.Events[0].Status != "interrupted" {
		t.Fatalf("restoring a legacy active record did not report its interrupted outcome: %+v, %v", events, failure)
	}
}

func TestRunStoreDoesNotDispatchWhenStartCannotBeRecorded(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	var executions atomic.Int32
	store, service := openWorkflowTestStore(t, root, t.TempDir(), func(context.Context, api.Revision, string) api.Run {
		executions.Add(1)
		return api.Run{}
	})
	defer store.Close()

	validation := service.Validate(api.ValidateRequest{YAML: "reviewed workflow"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: validation.RevisionID, Digest: validation.Digest})
	if failure != nil {
		t.Fatal(failure)
	}

	// Place a directory at the temporary fixture's file path so publication fails.
	if err := os.Remove(store.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.path, 0o700); err != nil {
		t.Fatal(err)
	}

	request := api.StartRequest{RevisionID: validation.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "unrecorded"}
	for range 2 {
		if run, failure := service.Start(request); run.ID != "" || failure == nil || failure.Status != http.StatusServiceUnavailable {
			t.Fatalf("failed store admitted a run: %+v, %v", run, failure)
		}
	}
	service.Wait()
	if executions.Load() != 0 || len(service.List()) != 0 {
		t.Fatal("a run was recorded or executed despite a failed publication")
	}
}

func openWorkflowTestStore(t *testing.T, root, workspace string, execute Execute) (*RunStore, *Service) {
	t.Helper()

	store, err := OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(context.Background(), "", func(string) error { return nil }, execute, infrastructure.NewWorkflowRunID)
	if err := service.RestoreState(store); err != nil {
		store.Close()
		t.Fatal(err)
	}
	return store, service
}
