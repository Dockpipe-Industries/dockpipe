//go:build linux

package application

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPConfiguredWorkflowAndEmbeddedProfileShareMonitorTools(t *testing.T) {
	const callerToken = "fixture-monitor-caller-000000000000000"
	const operatorToken = "fixture-monitor-operator-0000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()

	const source = `name: configured-monitor
steps:
  - kind: host
    cmd: |
      printf 'configured worker running\n'
      sleep 20
`
	digest, err := inlineMCPBundle(api.Revision{YAML: source}).Digest()
	if err != nil {
		t.Fatal(err)
	}
	worker := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 30}}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Bundles: []string{digest}}}
	state := startMCPPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), pairedCLIWorkerExecutable(t), worker, grants)
	scoped, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.HTTP.CloseIdleConnections()

	var target contract.FeatureTarget
	for target.Node == "" {
		catalogs, err := scoped.FeatureCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) == 1 {
			target = catalogs[0].Target
			break
		}
		waitForMCPFixture(t, ctx)
	}
	workspace := t.TempDir()
	config := filepath.Join(workspace, "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["commands"],"command_profiles":{"probe":{"executable":"/bin/echo","arguments":["embedded worker result"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx,
		"--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config,
		"--workflow-broker-state", state, "--workflow-worker", target.Node,
		"--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation,
	)
	sdk := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()

	validation := callWorkflowMCP[api.Validation](t, ctx, first, "dockpipe.workflow.validate", api.ValidateRequest{YAML: source})
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: validation.RevisionID, Digest: validation.Digest})
	if err != nil {
		t.Fatal(err)
	}
	run := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", api.StartRequest{
		RevisionID: validation.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "configured-monitor",
	})
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	for {
		view, err := sdk.MonitorRunLog(ctx, run.ID)
		if err == nil && view.Status == "running" && bytes.Contains(view.Log.Data, []byte("configured worker running\n")) {
			break
		}
		waitForMCPFixture(t, ctx)
	}
	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()

	ref := api.RunRequest{RunID: run.ID}
	job := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, second, "dockpipe.run.monitor", ref).Result
	if job.ID != run.ID || job.Target != target || job.BundleHash != digest || job.RequestedBy == "" {
		t.Fatalf("configured broker job did not match the approved run: %+v", job)
	}
	summary, err := sdk.MonitorRunSummary(ctx, run.ID)
	if err != nil || summary.ID != job.ID || summary.Target != job.Target || summary.Status != job.Status {
		t.Fatalf("configured broker summary did not match the monitored job: %+v, %v", summary, err)
	}
	cancelled := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, second, "dockpipe.run.monitor.cancel", ref).Result
	if cancelled.ID != run.ID || !cancelled.CancelRequested {
		t.Fatalf("monitor cancellation did not reach the configured broker: %+v", cancelled)
	}
	if result := waitMCPRun(t, ctx, sdk, run.ID); result.Status != "cancelled" || !result.CancelRequested {
		t.Fatalf("configured run did not report the broker cancellation: %+v", result)
	}
	events := callWorkflowMCP[api.RunEventsPage](t, ctx, second, "dockpipe.run.events", api.RunEventsRequest{RunID: run.ID, After: 1})
	if !events.Terminal || events.RunID != run.ID || len(events.Events) != 1 ||
		events.Events[0].Status != "cancelled" || !events.Events[0].CancelRequested {
		t.Fatalf("configured broker cancellation did not reach the resumed run events: %+v", events)
	}

	profiles, err := sdk.CommandProfiles(ctx)
	if err != nil || !slices.Equal(profiles, []string{"probe"}) {
		t.Fatalf("REST SDK command profile discovery: %v, %v", profiles, err)
	}
	profile := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, second, "dockpipe.cli.profile.start", map[string]string{
		"profile": "probe", "idempotency_key": "embedded-monitor",
	}).Result
	retried, err := sdk.StartCommandProfile(ctx, api.StartCommandProfileRequest{Profile: "probe", IdempotencyKey: "embedded-monitor"})
	if err != nil || retried.Submission != profile.Submission {
		t.Fatalf("REST SDK retried a different command profile job: %+v, %v", retried, err)
	}
	for {
		job, err := sdk.MonitorRun(ctx, profile.ID)
		if err != nil {
			t.Fatal(err)
		}
		if job.Resolved() {
			if job.Target == target || job.Status != "success" || job.Result == nil || job.Result.Log != "embedded worker result\n" {
				t.Fatalf("embedded job did not resolve through the same monitor: %+v", job)
			}
			summary, err := sdk.MonitorRunSummary(ctx, profile.ID)
			if err != nil || summary.ID != job.ID || summary.Status != job.Status ||
				summary.Result == nil || summary.Result.ExitCode != job.Result.ExitCode || summary.Result.Log != "" {
				t.Fatalf("embedded broker summary did not preserve the result metadata: %+v, %v", summary, err)
			}
			break
		}
		waitForMCPFixture(t, ctx)
	}
	_, err = sdk.CancelMonitoredRun(ctx, "../invalid")
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
}
