package workflowapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestRunStoreRestoresCancellationAfterWallClockMovesBackwards(t *testing.T) {
	store, err := OpenRunStore(filepath.Join(t.TempDir(), "state"), t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now()
	started := now.Add(-time.Minute)
	cancelled := now.Add(-2 * time.Minute)
	finished := now.Add(-3 * time.Minute)
	request := api.StartRequest{
		RevisionID: "803e353d15ea6485c6af59a083fd7fa4edb595674cd1906ef22beef1595afeda",
		Target:     "local", ApprovalID: "consumed", IdempotencyKey: "clock-change",
	}
	state := savedWorkflowState{Version: runStoreVersion, Scope: store.scope, Runs: []savedRun{{
		Run: api.Run{ID: "clock-change", RevisionID: request.RevisionID, Status: "cancelled",
			StartedAt: started, FinishedAt: &finished, CancelRequested: true},
		Key: request.IdempotencyKey, RequestFingerprint: startFingerprint(request),
		ExpiresAt: now.Add(retention), CancelRequestedAt: cancelled,
	}}}
	if err := infrastructure.WritePrivateJSON(store.path, state); err != nil {
		t.Fatal(err)
	}

	service := NewService(t.Context(), "", nil, nil, nil)
	if err := service.RestoreState(store); err != nil {
		t.Fatalf("backwards clock movement prevented restart: %v", err)
	}
	page, failure := service.RunEvents(api.RunEventsRequest{RunID: state.Runs[0].Run.ID})
	if failure != nil || !page.Terminal || len(page.Events) != 3 {
		t.Fatalf("could not read restored run history: %+v, %v", page, failure)
	}
	for index, eventType := range []string{"accepted", "cancellation_requested", "finished"} {
		event := page.Events[index]
		if event.Type != eventType || event.Sequence != uint64(index+1) {
			t.Fatalf("backwards wall times changed event order: %+v", page.Events)
		}
	}

	state.Runs[0].Run.CancelRequested = false
	if err := infrastructure.WritePrivateJSON(store.path, state); err != nil {
		t.Fatal(err)
	}
	service = NewService(t.Context(), "", nil, nil, nil)
	if err := service.RestoreState(store); err == nil {
		t.Fatal("restored a cancellation timestamp without the cancellation flag")
	}
}

func TestRunStoreDoesNotDispatchWhenStartCannotBeRecorded(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	var executions atomic.Int32
	store, service := openWorkflowTestStore(t, root, t.TempDir(), func(context.Context, api.Revision, string) api.Run {
		executions.Add(1)
		return api.Run{Status: "succeeded"}
	})
	defer store.Close()
	defer service.Wait()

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
	if executions.Load() != 0 || len(service.List()) != 0 {
		t.Fatal("a run was recorded or executed despite a failed publication")
	}
	if err := os.Remove(store.path); err != nil {
		t.Fatal(err)
	}

	run, failure := service.Start(request)
	if failure != nil || run.ID == "" {
		t.Fatalf("repaired state did not admit the original approved request: %+v, %v", run, failure)
	}
	service.Wait()
	retried, failure := service.Start(request)
	if failure != nil || retried.ID != run.ID || retried.Status != "succeeded" || executions.Load() != 1 {
		t.Fatalf("recovered admission did not dispatch exactly once: %+v, %v, executions %d", retried, failure, executions.Load())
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

func TestRunStoreRecoversBrokerResultWithoutDispatch(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	workspace := t.TempDir()
	request := api.StartRequest{Target: "local", IdempotencyKey: "broker-run"}
	original, stop := context.WithCancel(t.Context())
	defer stop()
	store, err := OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	executing := make(chan struct{})
	const authority = "7777777777777777777777777777777777777777777777777777777777777777"
	service := NewService(original, "", func(string) error { return nil }, func(ctx context.Context, _ api.Revision, _ string) api.Run {
		if !BindBrokerSubmission(ctx, authority) {
			t.Error("could not bind the original broker and caller")
		}
		close(executing)
		<-ctx.Done()
		if !MarkBrokerCancellation(ctx, true) {
			t.Error("could not reserve broker cancel dispatch")
		}
		return api.Run{Status: "unknown"}
	}, infrastructure.NewWorkflowRunID)
	owns := func(api.Revision) bool { return true }
	service.ReconcileBrokerRuns(owns, func(context.Context, api.Revision, string, bool) (api.Run, bool) {
		return api.Run{}, false
	})
	if err := service.RestoreState(store); err != nil {
		t.Fatal(err)
	}
	review := service.Validate(api.ValidateRequest{YAML: "original", Artifacts: []string{"report.txt"}})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	request.RevisionID, request.ApprovalID = review.RevisionID, approval.ID
	started, failure := service.Start(request)
	if failure != nil {
		t.Fatal(failure)
	}
	<-executing
	requested, failure := service.Cancel(started.ID)
	if failure != nil || !requested.CancelRequested {
		t.Fatalf("could not record cancellation before recovery: %+v, %v", requested, failure)
	}
	stop()
	service.Wait()

	// The verified broker payload was published before the terminal record.
	path, err := store.artifactPath(started.ID)
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string][]byte{"report.txt": []byte("broker artifact")}
	if err := infrastructure.WritePrivateJSONExclusive(path, payload); err != nil {
		t.Fatal(err)
	}
	store.Close()

	store, err = OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var executions atomic.Int32
	service = NewService(t.Context(), "", func(string) error { return nil }, func(context.Context, api.Revision, string) api.Run {
		executions.Add(1)
		return api.Run{Status: "failed"}
	}, infrastructure.NewWorkflowRunID)
	resolve := make(chan struct{})
	service.ReconcileBrokerRuns(owns, func(ctx context.Context, revision api.Revision, id string, cancelRequested bool) (api.Run, bool) {
		if id != started.ID || revision.ID != request.RevisionID {
			return api.Run{}, false
		}
		if !cancelRequested {
			t.Error("broker recovery lost the pending cancellation")
		}
		if BrokerSubmissionAuthority(ctx) != authority {
			t.Error("broker recovery lost the original submission authority")
		}
		if !BrokerCancellationMayHaveBeenSent(ctx) || MarkBrokerCancellation(ctx, true) {
			t.Error("broker recovery lost the uncertain cancellation reservation")
		}
		select {
		case <-ctx.Done():
			return api.Run{}, false
		case <-resolve:
			return api.Run{Status: "succeeded", Output: "broker result"}, true
		}
	})
	if err := service.RestoreState(store); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("startup removed the prospective broker payload: %v", err)
	}
	var artifactLoads atomic.Int32
	service.RetainArtifacts(func(context.Context, string) (map[string][]byte, error) {
		artifactLoads.Add(1)
		return nil, errors.New("broker payload no longer available")
	}, nil)
	service.ResumeBrokerRuns()

	held, failure := service.Start(request)
	if failure != nil || held.ID != started.ID || held.Status != "running" {
		t.Fatalf("lost the active run during recovery: %+v, %v", held, failure)
	}
	if _, _, failure := service.ArtifactResult(started.ID); failure == nil || failure.Status != http.StatusConflict {
		t.Fatalf("prospective artifact was exposed before reconciliation: %v", failure)
	}
	other := service.Validate(api.ValidateRequest{YAML: "another workflow"})
	next, failure := service.Approve(api.ApprovalRequest{RevisionID: other.RevisionID, Digest: other.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	_, failure = service.Start(api.StartRequest{
		Target: "local", RevisionID: other.RevisionID, ApprovalID: next.ID, IdempotencyKey: "another-run",
	})
	if failure == nil || failure.Status != http.StatusServiceUnavailable {
		t.Fatalf("admitted another run while broker recovery was pending: %v", failure)
	}

	close(resolve)
	service.Wait()
	result, failure := service.Get(started.ID)
	if failure != nil || result.Status != "succeeded" || !result.CancelRequested || result.Output != "broker result" || executions.Load() != 0 {
		t.Fatalf("did not recover the original result: %+v, %v; executions %d", result, failure, executions.Load())
	}
	selection, artifacts, failure := service.ArtifactResult(started.ID)
	if failure != nil || !slices.Equal(selection, []string{"report.txt"}) ||
		string(artifacts["report.txt"]) != "broker artifact" || artifactLoads.Load() != 0 {
		t.Fatalf("reconciliation lost the published broker payload: %v, %v, %v; loads %d", selection, artifacts, failure, artifactLoads.Load())
	}
}

func TestRunStoreRecoversValidationAndApprovalAfterWriteFailure(t *testing.T) {
	for _, action := range []string{"validate", "approve"} {
		t.Run(action, func(t *testing.T) {
			store, service := openWorkflowTestStore(t, filepath.Join(t.TempDir(), "state"), t.TempDir(), nil)
			defer store.Close()
			first := service.Validate(api.ValidateRequest{YAML: "already retained"})
			if first.RevisionID == "" {
				t.Fatal(first.Diagnostics)
			}

			if err := os.Remove(store.path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(store.path, 0o700); err != nil {
				t.Fatal(err)
			}
			request := api.ValidateRequest{YAML: "new revision"}
			approval := api.ApprovalRequest{RevisionID: first.RevisionID, Digest: first.Digest}
			if result := service.Validate(request); result.RevisionID != "" {
				t.Fatal("validation retained a revision while storage was unavailable")
			}
			if _, failure := service.Approve(approval); failure == nil || failure.Status != http.StatusServiceUnavailable {
				t.Fatalf("approval during storage outage: %v", failure)
			}
			if err := os.Remove(store.path); err != nil {
				t.Fatal(err)
			}

			if action == "validate" {
				if result := service.Validate(request); result.RevisionID == "" {
					t.Fatal(result.Diagnostics)
				}
			} else if _, failure := service.Approve(approval); failure != nil {
				t.Fatal(failure)
			}
		})
	}
}

func TestRunStoreDoesNotExposeUnrecordedTerminalResult(t *testing.T) {
	finish := make(chan struct{})
	store, service := openWorkflowTestStore(t, filepath.Join(t.TempDir(), "owner-state"), t.TempDir(),
		func(context.Context, api.Revision, string) api.Run {
			<-finish
			return api.Run{Status: "succeeded", Output: "retained output"}
		})
	defer store.Close()

	review := service.Validate(api.ValidateRequest{YAML: "reviewed workflow"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	started, failure := service.Start(api.StartRequest{
		Target: "local", RevisionID: review.RevisionID, ApprovalID: approval.ID, IdempotencyKey: "terminal-result",
	})
	if failure != nil {
		t.Fatal(failure)
	}
	if err := os.Remove(store.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, failure := service.Cancel(started.ID); failure == nil || failure.Status != http.StatusServiceUnavailable {
		t.Fatalf("acknowledged cancellation without durable state: %v", failure)
	}
	close(finish)
	service.workers.Wait()

	if result, failure := service.Get(started.ID); failure == nil || failure.Status != http.StatusServiceUnavailable || result.ID != "" {
		t.Fatalf("exposed an undurable result: %+v, %v", result, failure)
	}
	if err := os.Remove(store.path); err != nil {
		t.Fatal(err)
	}
	result, failure := service.Get(started.ID)
	if failure != nil || result.Status != "succeeded" || result.Output != "retained output" || result.CancelRequested {
		t.Fatalf("did not republish the terminal run after storage recovered: %+v, %v", result, failure)
	}
	next, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	if _, failure := service.Start(api.StartRequest{
		Target: "local", RevisionID: review.RevisionID, ApprovalID: next.ID, IdempotencyKey: "after-storage-recovery",
	}); failure != nil {
		t.Fatalf("storage recovered but admission stayed blocked: %v", failure)
	}
	service.Wait()
}

func TestRunStorePreservesExplicitLocalOwnership(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	workspace := t.TempDir()
	store, service := openWorkflowTestStore(t, root, workspace, nil)
	review := service.Validate(api.ValidateRequest{YAML: "local workflow"})
	service.runs["local-run"] = runRecord{
		run: api.Run{ID: "local-run", RevisionID: review.RevisionID, Status: "running", StartedAt: time.Now()},
		key: "local-request", requestFingerprint: startFingerprint(api.StartRequest{IdempotencyKey: "local-request"}),
	}
	if !service.saveState() {
		t.Fatal(service.publicationErr)
	}
	store.Close()

	store, err := OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service = NewService(t.Context(), "", nil, nil, nil)
	service.ReconcileBrokerRuns(func(api.Revision) bool { return true }, nil)
	if err := service.RestoreState(store); err != nil {
		t.Fatal(err)
	}
	run, failure := service.Get("local-run")
	if failure != nil || run.Status != "interrupted" || service.active {
		t.Fatalf("configuration changed ownership of a persisted local run: %+v, %v", run, failure)
	}
}

func TestReconciliationDoesNotAcknowledgeCancellationOfStoppedExecutor(t *testing.T) {
	reconciling := make(chan struct{})
	complete := make(chan struct{})
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	service := NewService(ctx, "", func(string) error { return nil }, func(context.Context, api.Revision, string) api.Run {
		return api.Run{Status: "unknown"}
	}, infrastructure.NewWorkflowRunID)
	service.ReconcileBrokerRuns(func(api.Revision) bool { return true }, func(ctx context.Context, _ api.Revision, _ string, _ bool) (api.Run, bool) {
		close(reconciling)
		select {
		case <-complete:
			return api.Run{Status: "succeeded"}, true
		case <-ctx.Done():
			return api.Run{}, false
		}
	})
	review := service.Validate(api.ValidateRequest{YAML: "broker workflow"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	run, failure := service.Start(api.StartRequest{
		Target: "local", RevisionID: review.RevisionID, ApprovalID: approval.ID, IdempotencyKey: "reconciling-run",
	})
	if failure != nil {
		t.Fatal(failure)
	}
	select {
	case <-reconciling:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, failure = service.Cancel(run.ID)
	close(complete)
	service.Wait()
	if failure == nil || failure.Status != http.StatusConflict {
		t.Fatalf("cancel was acknowledged without a live executor: %v", failure)
	}
}

func TestReconciliationCanDispatchPendingCancellation(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()

	executing := make(chan struct{})
	service := NewService(ctx, "", func(string) error { return nil }, func(ctx context.Context, _ api.Revision, _ string) api.Run {
		close(executing)
		<-ctx.Done()
		return api.Run{Status: "unknown"}
	}, infrastructure.NewWorkflowRunID)
	service.ReconcileBrokerRuns(func(api.Revision) bool { return true }, func(ctx context.Context, _ api.Revision, _ string, cancelRequested bool) (api.Run, bool) {
		if !cancelRequested {
			t.Error("broker recovery lost the pending cancellation")
		}
		if !MarkBrokerCancellation(ctx, true) || MarkBrokerCancellation(ctx, true) {
			t.Error("broker recovery could not reserve exactly one cancel dispatch")
		}
		return api.Run{Status: "cancelled", CancelRequested: true}, true
	})

	review := service.Validate(api.ValidateRequest{YAML: "broker workflow"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	run, failure := service.Start(api.StartRequest{
		Target: "local", RevisionID: review.RevisionID, ApprovalID: approval.ID, IdempotencyKey: "broker-cancel",
	})
	if failure != nil {
		t.Fatal(failure)
	}
	select {
	case <-executing:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, failure := service.Cancel(run.ID); failure != nil {
		t.Fatal(failure)
	}

	service.Wait()
	result, failure := service.Get(run.ID)
	if failure != nil || result.Status != "cancelled" || !result.CancelRequested {
		t.Fatalf("recovery did not complete the accepted cancellation: %+v, %v", result, failure)
	}
}

func TestRunStoreRetriesClearAfterKnownCancellationNonDispatch(t *testing.T) {
	store, service := openWorkflowTestStore(t, filepath.Join(t.TempDir(), "owner-state"), t.TempDir(), nil)
	defer store.Close()

	const id = "broker-run"
	service.runs[id] = runRecord{run: api.Run{ID: id, Status: "running"}, brokerOwned: true}
	observation := service.observeRun(id)
	if !observation.markCancellation(true) {
		t.Fatal("could not reserve cancellation")
	}

	// Make the atomic publication fail until the original store is restored.
	parked := store.path + ".parked"
	if err := os.Rename(store.path, parked); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if observation.markCancellation(false) || observation.cancellationMayHaveBeenSent() {
		t.Fatal("failed to keep the proven non-dispatch distinct from an uncertain write")
	}
	if observation.markCancellation(true) {
		t.Fatal("another cancel was authorized before the durable clear")
	}

	if err := os.Remove(store.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(parked, store.path); err != nil {
		t.Fatal(err)
	}
	recovery := service.observeRun(id)
	if !recovery.markCancellation(true) || recovery.markCancellation(true) {
		t.Fatal("recovery could not clear and reserve exactly one new cancel")
	}
}

func TestRunStoreReleasesRestartBeforeBrokerDispatch(t *testing.T) {
	root, workspace := filepath.Join(t.TempDir(), "owner-state"), t.TempDir()
	store, err := OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}

	var reachedExecutor atomic.Bool
	service := NewService(t.Context(), "", func(string) error { return nil }, func(context.Context, api.Revision, string) api.Run {
		reachedExecutor.Store(true)
		return api.Run{Status: "unknown"}
	}, infrastructure.NewWorkflowRunID)
	service.brokerOwnsExecution = func(api.Revision) bool { return true }
	if err := service.RestoreState(store); err != nil {
		t.Fatal(err)
	}
	review := service.Validate(api.ValidateRequest{YAML: "broker workflow"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	request := api.StartRequest{Target: "local", RevisionID: review.RevisionID, ApprovalID: approval.ID, IdempotencyKey: "before-dispatch"}
	// Simulate interruption with only the first, pre-dispatch state write durable.
	service.reconcile = func(context.Context, api.Revision, string, bool) (api.Run, bool) {
		return api.Run{}, false
	}
	ctx, stop := context.WithCancel(t.Context())
	service.ctx = ctx
	run, failure := service.Start(request)
	if failure != nil {
		stop()
		t.Fatal(failure)
	}
	stop()
	service.Wait()
	store.Close()
	if !reachedExecutor.Load() {
		t.Fatal("test did not enter the executor")
	}

	store, err = OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	restarted := NewService(t.Context(), "", func(string) error { return nil }, nil, infrastructure.NewWorkflowRunID)
	if err := restarted.RestoreState(store); err != nil {
		t.Fatal(err)
	}
	result, failure := restarted.Get(run.ID)
	if failure != nil || result.Status != "failed" || !strings.Contains(result.FailureReason, "before the workflow submission could be sent") || restarted.active {
		t.Fatalf("restart did not release the unsent broker run: %+v, %v", result, failure)
	}
}
