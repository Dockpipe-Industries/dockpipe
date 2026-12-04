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

func TestRESTConfiguredWorkflowAndEmbeddedProfileShareMonitorTools(t *testing.T) {
	const callerToken = "fixture-monitor-caller-000000000000000"
	const operatorToken = "fixture-monitor-operator-0000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()

	const source = `name: configured-monitor
steps:
  - kind: host
    cmd: |
      printf 'configured worker running\n'
      # The worker's delivery deadline bounds this loop if cancellation fails.
      while :; do sleep 0.1; done
`
	digest, err := inlineWorkflowBundle(api.Revision{YAML: source}).Digest()
	if err != nil {
		t.Fatal(err)
	}
	worker := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 30}}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Bundles: []string{digest}}}
	state := startPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), pairedCLIWorkerExecutable(t), worker, grants)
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
		waitForRESTFixture(t, ctx)
	}
	workspace := t.TempDir()
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["commands"],"command_profiles":{"probe":{"executable":"/bin/echo","arguments":["embedded worker result"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowAPITestServer(t, ctx,
		"--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config,
		"--workflow-broker-state", state, "--workflow-worker", target.Node,
		"--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation,
	)
	sdk := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := api.NewClient(base, callerToken, nil)

	validation, validationErr := first.Validate(ctx, api.ValidateRequest{YAML: source})
	if validationErr != nil {
		t.Fatal(validationErr)
	}
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: validation.RevisionID, Digest: validation.Digest})
	if err != nil {
		t.Fatal(err)
	}
	run, runErr := first.Start(ctx, api.StartRequest{
		RevisionID: validation.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "configured-monitor",
	})
	if runErr != nil {
		t.Fatal(runErr)
	}

	for {
		view, err := sdk.MonitorRunLog(ctx, run.ID)
		if err == nil {
			if view.Status == "running" && bytes.Contains(view.Log.Data, []byte("configured worker running\n")) {
				break
			}
			switch view.Status {
			case "success", "failure", "cancelled":
				job, err := sdk.MonitorRun(ctx, run.ID)
				t.Fatalf("configured worker reached %q before publishing live output: log %q, result %+v, monitor error %v",
					view.Status, view.Log.Data, job.Result, err)
			}
		}
		waitForRESTFixture(t, ctx)
	}
	second := api.NewClient(base, callerToken, nil)

	ref := api.RunRequest{RunID: run.ID}
	job := callWorkflowCapability[contract.Job](t, ctx, second, "dockpipe.run.monitor", ref)
	if job.ID != run.ID || job.Target != target || job.BundleHash != digest || job.RequestedBy == "" {
		t.Fatalf("configured broker job did not match the approved run: %+v", job)
	}
	summary, err := sdk.MonitorRunSummary(ctx, run.ID)
	if err != nil || summary.ID != job.ID || summary.Target != job.Target || summary.Status != job.Status {
		t.Fatalf("configured broker summary did not match the monitored job: %+v, %v", summary, err)
	}
	cancelled := callWorkflowCapability[contract.Job](t, ctx, second, "dockpipe.run.monitor.cancel", ref)
	if cancelled.ID != run.ID || !cancelled.CancelRequested {
		t.Fatalf("monitor cancellation did not reach the configured broker: %+v", cancelled)
	}
	if result := waitRESTRun(t, ctx, sdk, run.ID); result.Status != "cancelled" || !result.CancelRequested {
		t.Fatalf("configured run did not report the broker cancellation: %+v", result)
	}
	events, eventsErr := second.ReadRunEvents(ctx, api.RunEventsRequest{RunID: run.ID, After: 1})
	if eventsErr != nil {
		t.Fatal(eventsErr)
	}
	if !events.Terminal || events.RunID != run.ID || len(events.Events) != 1 ||
		events.Events[0].Status != "cancelled" || !events.Events[0].CancelRequested {
		t.Fatalf("configured broker cancellation did not reach the resumed run events: %+v", events)
	}

	profiles, err := sdk.CommandProfiles(ctx)
	if err != nil || !slices.Equal(profiles, []string{"probe"}) {
		t.Fatalf("REST SDK command profile discovery: %v, %v", profiles, err)
	}
	profile := callWorkflowCapability[contract.Job](t, ctx, second, "dockpipe.cli.profile.start", map[string]string{
		"profile": "probe", "idempotency_key": "embedded-monitor",
	})
	if err := profile.Target.Validate(); err != nil {
		t.Fatalf("embedded command profile did not identify the admitted worker: %+v, %v", profile.Target, err)
	}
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
			if job.Target == target || job.Target != profile.Target ||
				job.Status != "success" || job.Result == nil || job.Result.Log != "embedded worker result\n" {
				t.Fatalf("embedded job did not resolve through the same monitor: %+v", job)
			}
			summary, err := sdk.MonitorRunSummary(ctx, profile.ID)
			if err != nil || summary.ID != job.ID || summary.Status != job.Status ||
				summary.Result == nil || summary.Result.ExitCode != job.Result.ExitCode || summary.Result.Log != "" {
				t.Fatalf("embedded broker summary did not preserve the result metadata: %+v, %v", summary, err)
			}
			break
		}
		waitForRESTFixture(t, ctx)
	}
	_, err = sdk.CancelMonitoredRun(ctx, "../invalid")
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
}
