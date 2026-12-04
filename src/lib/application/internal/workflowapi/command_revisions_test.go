package workflowapi

import (
	"context"
	"net/http"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestApprovedCommandKeepsExactArgumentsAcrossRestart(t *testing.T) {
	workspace := t.TempDir()
	root := filepath.Join(t.TempDir(), "private-runs")

	var calls atomic.Int32
	var observed []string
	execute := func(_ context.Context, arguments []string, _ string) api.Run {
		calls.Add(1)
		observed = append([]string(nil), arguments...)
		code := 0
		return api.Run{Status: "succeeded", ExitCode: &code, Output: "command output"}
	}

	store, err := OpenRunStore(root, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(context.Background(), "", func(string) error { return nil }, func(context.Context, api.Revision, string) api.Run {
		return api.Run{Status: "failed"}
	}, infrastructure.NewWorkflowRunID)
	service.EnableCommands(execute, api.CommandHelp{}, api.WorkflowWorker{})
	if err := service.RestoreState(store); err != nil {
		store.Close()
		t.Fatal(err)
	}

	arguments := []string{"get", "workdir", "--workdir", "/path with spaces"}
	first := service.PrepareCommand(api.CommandRequest{Arguments: arguments})
	if first.RevisionID == "" {
		store.Close()
		t.Fatalf("could not retain command: %+v", first)
	}
	arguments[3] = "/different path"
	second := service.PrepareCommand(api.CommandRequest{Arguments: arguments})
	review, failure := service.Revision(first.RevisionID)
	if failure != nil || review.Kind != commandRevisionKind || review.Command.Arguments[3] != "/path with spaces" {
		store.Close()
		t.Fatalf("approval readback changed: %+v, %v", review, failure)
	}
	review.Command.Arguments[0] = "altered"
	approved, failure := service.Approve(api.ApprovalRequest{RevisionID: first.RevisionID, Digest: first.Digest})
	if failure != nil {
		store.Close()
		t.Fatal(failure)
	}
	request := api.StartRequest{RevisionID: second.RevisionID, Target: "local", ApprovalID: approved.ID, IdempotencyKey: "cli-request"}
	if _, failure = service.Start(request); failure == nil || failure.Status != http.StatusForbidden {
		store.Close()
		t.Fatalf("approval authorized different arguments: %v", failure)
	}

	request.RevisionID = first.RevisionID
	run, failure := service.Start(request)
	if failure != nil {
		store.Close()
		t.Fatal(failure)
	}
	service.Wait()
	store.Close()

	expected := []string{"get", "workdir", "--workdir", "/path with spaces"}
	if calls.Load() != 1 || !reflect.DeepEqual(observed, expected) {
		t.Fatalf("unexpected command vector: %q, calls %d", observed, calls.Load())
	}

	store, restored := openWorkflowTestStore(t, root, workspace, nil)
	defer store.Close()
	readBack, failure := restored.Start(request)
	if failure != nil || readBack.ID != run.ID || readBack.Output != "command output" || readBack.Status != "succeeded" {
		t.Fatalf("approved command did not survive restart: %+v, %v", readBack, failure)
	}
	next, failure := restored.Approve(api.ApprovalRequest{RevisionID: second.RevisionID, Digest: second.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	request = api.StartRequest{RevisionID: second.RevisionID, Target: "local", ApprovalID: next.ID, IdempotencyKey: "new-cli-request"}
	if _, failure = restored.Start(request); failure == nil || failure.Status != http.StatusForbidden || calls.Load() != 1 {
		t.Fatalf("commands ran after capability was disabled: %v", failure)
	}
}

func TestCommandRevisionRejectsInvalidAndInternalArguments(t *testing.T) {
	service := NewService(context.Background(), "", nil, nil, nil)
	service.EnableCommands(func(context.Context, []string, string) api.Run { return api.Run{} }, api.CommandHelp{}, api.WorkflowWorker{})

	for _, arguments := range [][]string{nil, {"__state"}, {"workflow", "serve"}, {"terminal", "recovery"}, {"get", "a\x00b"}} {
		result := service.PrepareCommand(api.CommandRequest{Arguments: arguments})
		if result.RevisionID != "" || len(result.Diagnostics) == 0 {
			t.Fatalf("unexpectedly accepted %q: %+v", arguments, result)
		}
	}
}
