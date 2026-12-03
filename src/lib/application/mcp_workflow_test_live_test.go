//go:build linux

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPWorkflowTestsWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-workflow-test-caller-token-00000"
	const operatorToken = "fixture-workflow-test-operator-token-000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	workspace := t.TempDir()
	write := func(path, source string) {
		t.Helper()
		path = filepath.Join(workspace, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("dockpipe.config.json", `{"compile":{"workflows":["fixtures"]}}`)
	write("capabilities.json", "{}")
	write("fixtures/pass/config.yml", "name: pass\nsteps: []\n")
	write("fixtures/pass/tests/run.sh", `#!/usr/bin/env bash
set -eu
test "$DOCKPIPE_WORKFLOW_TEST" = 1
test "$DOCKPIPE_WORKFLOW_NAME" = pass
printf 'workflow test passed\n' >> "$DOCKPIPE_WORKDIR/test.receipt"
printf 'selected fixture output\n'
`)
	write("fixtures/fail/config.yml", "name: fail\nsteps: []\n")
	write("fixtures/fail/tests/run.sh", "#!/usr/bin/env bash\nprintf 'failing fixture output\\n'\nexit 7\n")

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"), "--allow-cli-invocations")
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()

	pass := api.CommandRequest{Arguments: []string{"workflow", "test", "--only", "pass"}}
	prepared := callWorkflowMCP[api.Validation](t, ctx, first, "dockpipe.cli.prepare", pass)
	restPrepared, err := caller.PrepareCommand(ctx, pass)
	if err != nil || prepared.RevisionID == "" || restPrepared.RevisionID != prepared.RevisionID || restPrepared.Digest != prepared.Digest {
		t.Fatalf("workflow test review differs between REST and MCP: %+v vs %+v, %v", restPrepared, prepared, err)
	}
	review, err := operator.Revision(ctx, prepared.RevisionID)
	if err != nil || review.Command == nil || !slices.Equal(review.Command.Arguments, pass.Arguments) || review.Worker.Fingerprint == "" {
		t.Fatalf("operator did not receive the exact workflow test command and worker: %+v, %v", review, err)
	}

	request := api.StartRequest{RevisionID: prepared.RevisionID, Target: "local", IdempotencyKey: "pass"}
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	receipt := filepath.Join(workspace, "test.receipt")
	if _, err := os.Stat(receipt); !os.IsNotExist(err) {
		t.Fatalf("workflow test ran without approval: %v", err)
	}
	approve := func(revision api.Validation) string {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: revision.RevisionID, Digest: revision.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return approval.ID
	}

	request.ApprovalID = approve(prepared)
	started := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.cli.run", request)
	if started.ID == "" {
		t.Fatal("workflow test did not return a run ID")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()
	retried, err := caller.Start(ctx, request)
	if err != nil || retried.ID != started.ID {
		t.Fatalf("workflow test retry got a different run: %+v, %v", retried, err)
	}
	completed := waitMCPRun(t, ctx, caller, started.ID)
	result := callWorkflowMCP[api.Run](t, ctx, second, "dockpipe.run.get", api.RunRequest{RunID: started.ID})
	if completed.Status != "succeeded" || result.ID != started.ID || result.Status != completed.Status ||
		result.ExitCode == nil || *result.ExitCode != 0 || !strings.Contains(result.Output, "selected fixture output") {
		t.Fatalf("second client did not receive the successful workflow test result: %+v", result)
	}
	job, err := caller.MonitorRunSummary(ctx, started.ID)
	if err != nil || job.ID != started.ID || job.Status != "success" {
		t.Fatalf("workflow test did not use the shared monitor: %+v, %v", job, err)
	}
	data, err := os.ReadFile(receipt)
	if err != nil || string(data) != "workflow test passed\n" {
		t.Fatalf("approved workflow test did not run exactly once: %q, %v", data, err)
	}

	failing, err := caller.PrepareCommand(ctx, api.CommandRequest{Arguments: []string{"workflow", "test", "--only", "fail"}})
	if err != nil || failing.RevisionID == "" {
		t.Fatalf("could not prepare the failing fixture: %+v, %v", failing, err)
	}
	failed, err := caller.Start(ctx, api.StartRequest{
		RevisionID: failing.RevisionID, Target: "local", ApprovalID: approve(failing), IdempotencyKey: "fail",
	})
	if err != nil {
		t.Fatal(err)
	}
	failed = waitMCPRun(t, ctx, caller, failed.ID)
	if failed.Status != "failed" || failed.ExitCode == nil || *failed.ExitCode == 0 ||
		!strings.Contains(failed.Output, "failing fixture output") {
		t.Fatalf("workflow test failure was lost: %+v", failed)
	}
}
