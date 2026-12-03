//go:build linux

package application

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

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
	args := []string{"--workdir", workspace, "--allow-submitted-workflows", "--allow-cli-invocations", "--run-store", filepath.Join(t.TempDir(), "owner-state")}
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

	const multiStep = `name: submitted
steps:
  - id: first
    kind: host
    cmd: printf 'first\n'
  - id: second
    kind: host
    cmd: printf 'second\n'
`
	accepted := callWorkflowMCP[api.Validation](t, ctx, session, "dockpipe.workflow.validate", api.ValidateRequest{YAML: multiStep})
	reviewed, err := operator.Revision(ctx, accepted.RevisionID)
	if err != nil || reviewed.YAML != multiStep || reviewed.Digest != accepted.Digest {
		t.Fatalf("operator read a different revision: %+v, %v", reviewed, err)
	}
	clientRevision := callWorkflowMCP[api.Revision](t, ctx, session, "dockpipe.workflow.revision.get", api.RevisionRequest{RevisionID: reviewed.ID})
	if clientRevision != reviewed {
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
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}

	waitMCPStepStart(t, ctx, filepath.Join(workspace, "running"))
	other := connectWorkflowMCP(t, ctx, base, callerToken)
	defer other.Close()
	list := callWorkflowMCP[api.RunList](t, ctx, other, "dockpipe.run.list", struct{}{})
	if len(list.Runs) != 2 || list.Runs[0].ID != running.ID || list.Runs[0].Status != "running" || list.Runs[1].Output != "" {
		t.Fatalf("unexpected run summaries: %+v", list)
	}
	cancelling := callWorkflowMCP[api.Run](t, ctx, other, "dockpipe.run.cancel", api.RunRequest{RunID: running.ID})
	if !cancelling.CancelRequested {
		t.Fatalf("cancel request was not recorded: %+v", cancelling)
	}

	cancelled := waitMCPRun(t, ctx, caller, running.ID)
	if cancelled.Status != "cancelled" || !cancelled.CancelRequested || cancelled.FinishedAt == nil {
		t.Fatalf("run did not report terminal cancellation: %+v", cancelled)
	}
	if _, err := os.Stat(filepath.Join(workspace, "unexpected")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled workflow reached its final command, stat: %v", err)
	}

	shutdown()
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
