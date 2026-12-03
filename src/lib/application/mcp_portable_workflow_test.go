//go:build linux || darwin || windows

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPortableWorkflowLifecycle(t *testing.T) {
	const caller = "fixture-portable-caller-0000000000000"
	const operator = "fixture-portable-operator-00000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", caller)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operator)

	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()

	workspace := t.TempDir()
	store := filepath.Join(t.TempDir(), "run-state")
	args := []string{"--workdir", workspace, "--allow-submitted-workflows", "--run-store", store}
	address, shutdown := startWorkflowMCPTestServer(t, ctx, args...)
	first := connectWorkflowMCP(t, ctx, address, caller)
	defer first.Close()
	callerSDK := api.NewClient(address, caller, nil)
	operatorSDK := api.NewClient(address, operator, nil)

	command := `printf 'portable-started\n'
while [ ! -f release ]; do sleep 0.05; done
test -z "$DOCKPIPE_MCP_TOKEN$DOCKPIPE_MCP_OPERATOR_TOKEN" || exit 9
test -n "$DOCKPIPE_RUN_ID" || exit 10
printf 'portable-complete\n'`
	if runtime.GOOS == "windows" {
		command = `Write-Output 'portable-started'
while (-not (Test-Path -LiteralPath 'release')) { Start-Sleep -Milliseconds 50 }
if ($env:DOCKPIPE_MCP_TOKEN -or $env:DOCKPIPE_MCP_OPERATOR_TOKEN) { exit 9 }
if (-not $env:DOCKPIPE_RUN_ID) { exit 10 }
Write-Output 'portable-complete'`
	}
	source := "name: portable-fixture\nsteps:\n  - kind: host\n    cmd: |\n      " + strings.ReplaceAll(command, "\n", "\n      ") + "\n"
	review := callWorkflowMCP[api.Validation](t, ctx, first, "dockpipe.workflow.validate", api.ValidateRequest{YAML: source})
	if review.RevisionID == "" {
		t.Fatalf("workflow validation failed: %+v", review)
	}
	request := api.StartRequest{RevisionID: review.RevisionID, Target: "local", IdempotencyKey: "portable-lifecycle"}
	_, err := callerSDK.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	approval, err := operatorSDK.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = approval.ID
	started := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", request)
	if started.ID == "" {
		t.Fatalf("approval produced no run ID: %+v", started)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := api.NewClient(address, caller, nil)
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	wait := func(want string) api.Run {
		t.Helper()
		for {
			run, err := second.Get(ctx, started.ID)
			if err != nil {
				t.Fatal(err)
			}
			if run.Status == want {
				return run
			}
			if run.Status != "running" {
				t.Fatalf("run reached %s while waiting for %s: %+v", run.Status, want, run)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ticker.C:
			}
		}
	}
	wait("running")
	if err := os.WriteFile(filepath.Join(workspace, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	completed := wait("succeeded")
	if !strings.Contains(completed.Output, "portable-started") || !strings.Contains(completed.Output, "portable-complete") {
		t.Fatalf("reconnected SDK returned incomplete output: %+v", completed)
	}
	job, err := second.MonitorRunSummary(ctx, started.ID)
	if err != nil || job.ID != started.ID || job.Target.Fingerprint == "" {
		t.Fatalf("embedded monitor lost the run or its worker: %+v, %v", job, err)
	}

	shutdown()
	address, _ = startWorkflowMCPTestServer(t, ctx, args...)
	restarted := api.NewClient(address, caller, nil)
	reopened, err := restarted.Get(ctx, started.ID)
	if err != nil || reopened.Status != completed.Status || reopened.Output != completed.Output {
		t.Fatalf("listener restart lost the completed result: %+v, %v", reopened, err)
	}
	retained, err := restarted.MonitorRunSummary(ctx, started.ID)
	if err != nil || retained.ID != job.ID || retained.Target != job.Target {
		t.Fatalf("listener restart lost the original worker identity: %+v, %v", retained, err)
	}
}
