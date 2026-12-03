//go:build linux

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPWorkspaceWorkflowRunWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-saved-workflow-caller-000000000"
	const operatorToken = "fixture-saved-workflow-operator-00000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	workspace := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(workspace, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("dockpipe.config.json", "{}")
	write("capabilities.json", `{"enable":["workflows.read","workflows.run"]}`)
	const path = "fixture/config.yml"
	const imported = "fixture/steps.yml"
	write(path, "name: saved-workflow\nimports: [steps.yml]\n")
	write(imported, "steps: [{id: imported, kind: host, cmd: 'echo original > \"$DOCKPIPE_WORKDIR/fixture-marker\"'}]\n")

	ctx, cancel := context.WithTimeout(t.Context(), 26*time.Second)
	defer cancel()
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"))
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()

	validate := func() api.WorkspaceWorkflowRunRequest {
		t.Helper()
		valid, err := caller.ValidateWorkspaceWorkflow(ctx, api.WorkspaceWorkflowRequest{Path: path})
		if err != nil || valid.Digest == "" {
			t.Fatalf("saved workflow did not validate: %+v, %v", valid, err)
		}
		return api.WorkspaceWorkflowRunRequest{Path: path, Digest: valid.Digest}
	}
	approve := func(review api.Validation, key string) api.StartRequest {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return api.StartRequest{RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: key}
	}

	initial := validate()
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.workflow.workspace.prepare_run", initial).Result
	direct, err := caller.PrepareWorkspaceWorkflow(ctx, initial)
	if err != nil || review.RevisionID == "" || direct.RevisionID != review.RevisionID || direct.Digest != review.Digest || len(direct.Diagnostics) != 0 || len(review.Diagnostics) != 0 {
		t.Fatalf("MCP and SDK did not prepare the same revision: %+v, %+v, %v", review, direct, err)
	}
	_, err = caller.PrepareCommand(ctx, api.CommandRequest{Arguments: []string{"get", "workdir"}})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
	_, err = caller.Start(ctx, api.StartRequest{RevisionID: review.RevisionID, Target: "local", IdempotencyKey: "unapproved"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	stale := approve(review, "stale")
	write(imported, "steps: [{id: imported, kind: host, cmd: 'echo replacement >> \"$DOCKPIPE_WORKDIR/fixture-marker\"'}]\n")
	_, err = caller.PrepareWorkspaceWorkflow(ctx, initial)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	started, err := caller.Start(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if failure := waitMCPRun(t, ctx, caller, started.ID); failure.Status != "failed" ||
		!strings.Contains(failure.Output, "saved workflow or its imports changed after approval") {
		t.Fatalf("start did not reject changed imports: %+v", failure)
	}
	marker := filepath.Join(workspace, "fixture-marker")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("stale approval executed the workflow: %v", err)
	}

	replacement, err := caller.PrepareWorkspaceWorkflow(ctx, validate())
	if err != nil || replacement.RevisionID == "" || replacement.RevisionID == review.RevisionID {
		t.Fatalf("replacement did not get a distinct review: %+v, %v", replacement, err)
	}
	request := approve(replacement, "replacement")
	started = callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", request)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()
	retried, err := caller.Start(ctx, request)
	if err != nil || retried.ID != started.ID {
		t.Fatalf("retry did not preserve the saved workflow run: %+v, %v", retried, err)
	}
	if result := waitMCPRun(t, ctx, caller, started.ID); result.Status != "succeeded" {
		t.Fatalf("reviewed workflow did not execute through the CLI: %+v", result)
	}
	result := callWorkflowMCP[api.Run](t, ctx, second, "dockpipe.run.get", api.RunRequest{RunID: started.ID})
	if result.ID != started.ID || result.Status != "succeeded" {
		t.Fatalf("reconnecting MCP caller received the wrong result: %+v", result)
	}
	job, err := caller.MonitorRunSummary(ctx, started.ID)
	if err != nil || job.ID != started.ID || job.Status != "success" {
		t.Fatalf("saved workflow did not use the shared monitor: %+v, %v", job, err)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "replacement\n" {
		t.Fatalf("approved workflow did not execute exactly once: %q, %v", data, err)
	}
}
