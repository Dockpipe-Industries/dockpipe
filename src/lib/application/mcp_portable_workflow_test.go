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
$release = Join-Path $env:DOCKPIPE_WORKDIR 'release'
while (-not [System.IO.File]::Exists($release)) { Start-Sleep -Milliseconds 50 }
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
	wait := func(id, want string) api.Run {
		t.Helper()
		for {
			run, err := second.Get(ctx, id)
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
	waitForOutput := func(id string) {
		t.Helper()
		startup, stop := context.WithTimeout(ctx, 12*time.Second)
		defer stop()

		for {
			output, logErr := second.MonitorRunLog(startup, id)
			if logErr == nil && strings.Contains(string(output.Log.Data), "portable-started") {
				return
			}
			run, err := second.Get(startup, id)
			if err != nil || run.Status != "running" {
				t.Fatalf("run ended before producing live output: %+v, %v (broker output %q, %v)", run, err, output.Log.Data, logErr)
			}
			select {
			case <-startup.Done():
				t.Fatalf("native command did not produce its startup marker: status %s, broker output %q, %v", run.Status, output.Log.Data, logErr)
			case <-ticker.C:
			}
		}
	}
	waitForOutput(started.ID)
	if err := os.WriteFile(filepath.Join(workspace, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	completed := wait(started.ID, "succeeded")
	if !strings.Contains(completed.Output, "portable-started") || !strings.Contains(completed.Output, "portable-complete") {
		t.Fatalf("reconnected SDK returned incomplete output: %+v", completed)
	}
	job, err := second.MonitorRunSummary(ctx, started.ID)
	if err != nil || job.ID != started.ID || job.Target.Fingerprint == "" {
		t.Fatalf("embedded monitor lost the run or its worker: %+v, %v", job, err)
	}

	if err := os.Remove(filepath.Join(workspace, "release")); err != nil {
		t.Fatal(err)
	}
	approval, err = operatorSDK.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = approval.ID
	request.IdempotencyKey = "portable-cancellation"
	active, err := second.Start(ctx, request)
	if err != nil {
		t.Fatal(err)
	}

	waitForOutput(active.ID)
	client := connectWorkflowMCP(t, ctx, address, caller)
	defer client.Close()
	cancelling := callWorkflowMCP[api.Run](t, ctx, client, "dockpipe.run.cancel", api.RunRequest{RunID: active.ID})
	if !cancelling.CancelRequested {
		t.Fatalf("cancel request was not recorded: %+v", cancelling)
	}
	cancelled := wait(active.ID, "cancelled")
	if cancelled.FinishedAt == nil || strings.Contains(cancelled.Output, "portable-complete") {
		t.Fatalf("native workflow did not stop after cancellation: %+v", cancelled)
	}
	cancelledJob, err := second.MonitorRunSummary(ctx, active.ID)
	if err != nil || cancelledJob.Status != "cancelled" || cancelledJob.Target != job.Target {
		t.Fatalf("embedded monitor lost cancellation or its worker: %+v, %v", cancelledJob, err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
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
	retainedCancellation, err := restarted.MonitorRunSummary(ctx, active.ID)
	if err != nil || retainedCancellation.Status != cancelledJob.Status || retainedCancellation.Target != cancelledJob.Target {
		t.Fatalf("listener restart lost the monitored cancellation: %+v, %v", retainedCancellation, err)
	}
}
