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

	"dockpipe/src/lib/application/internal/remotecmd"
	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPEmbeddedWorkflowTestRunsApprovedSource(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	t.Run("embedded only", func(t *testing.T) {
		testMCPEmbeddedWorkflowTest(t, executable, false)
	})
	t.Run("embedded and paired", func(t *testing.T) {
		testMCPEmbeddedWorkflowTest(t, executable, true)
	})
}

func testMCPEmbeddedWorkflowTest(t *testing.T, executable string, mixed bool) {
	t.Helper()
	const token = "fixture-embedded-test-caller-0000000000"
	const operatorToken = "fixture-embedded-test-operator-00000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()

	workspace := t.TempDir()
	write := func(path, data string) {
		t.Helper()
		target := filepath.Join(workspace, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const workflow = "workflows/smoke/config.yml"
	const script = "workflows/smoke/tests/run.sh"
	const fixture = "workflows/smoke/fixture.txt"
	write("capabilities.json", `{"enable":["workflows.read","workflows.run"]}`)
	write(workflow, "name: smoke\nsteps: [{kind: host, cmd: 'exit 19'}]\n")
	write(script, `#!/bin/sh
set -eu
test "$DOCKPIPE_WORKFLOW_TEST" = 1
test "$DOCKPIPE_WORKFLOW_NAME" = smoke
test -z "${DOCKPIPE_MCP_TOKEN:-}${DOCKPIPE_MCP_OPERATOR_TOKEN:-}"
cat fixture.txt > "$DOCKPIPE_WORKDIR/result.txt"
echo embedded-reviewed-test
`)
	write(fixture, "reviewed-fixture")
	var options []string
	var configured contract.FeatureTarget
	if mixed {
		configured, options = configureMCPEmbeddedTestPairedFixture(t, ctx, executable)
	}
	state := filepath.Join(t.TempDir(), "run-store")
	base, shutdown := runMCPFixtureCLI(t, ctx, executable, workspace, state, options...)
	caller, operator := api.NewClient(base, token, nil), api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, token)
	workflowReview, err := caller.ValidateWorkspaceWorkflow(ctx, api.WorkspaceWorkflowRequest{Path: workflow})
	if err != nil || workflowReview.Digest == "" {
		t.Fatalf("validate fixture workflow: %+v, %v", workflowReview, err)
	}
	request := api.WorkspaceWorkflowTestRunRequest{
		Name: "smoke", Digest: workflowReview.Digest, Target: "local",
		Files: []contract.BundleFileSelection{{Path: fixture}}, Artifacts: []string{"result.txt"},
	}
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.workflow.workspace.prepare_test", request).Result
	if review.RevisionID == "" {
		t.Fatalf("prepare embedded test: %+v", review)
	}
	retained, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || retained.Worker.Fingerprint == "" || retained.Worker.Fingerprint == configured.Fingerprint ||
		retained.WorkspaceDelivery == nil || retained.WorkspaceDelivery.Bundle.TestScript != script {
		t.Fatalf("review did not identify the embedded worker and exact test: %+v, %v", retained, err)
	}
	start := api.StartRequest{Target: "local", RevisionID: review.RevisionID, IdempotencyKey: "embedded-reviewed-test"}
	_, err = caller.Start(ctx, start)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	write(script, "#!/bin/sh\nexit 83\n")
	write(fixture, "unreviewed-fixture")
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	start.ApprovalID = approval.ID
	wrong := start
	wrong.Target = "paired"
	_, err = caller.Start(ctx, wrong)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	run := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", start)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	result := waitMCPRun(t, ctx, caller, run.ID)
	if result.Status != "succeeded" || !strings.Contains(result.Output, "embedded-reviewed-test") {
		t.Fatalf("embedded worker did not execute the captured test: %+v", result)
	}
	job, err := caller.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.Target.Fingerprint != retained.Worker.Fingerprint ||
		job.BundleHash != retained.WorkspaceDelivery.BundleDigest || job.RequestedBy == "" {
		t.Fatalf("embedded test did not reach the signed shared monitor: %+v, %v", job, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "result.txt")); !os.IsNotExist(err) {
		t.Fatalf("staged output appeared in the live workspace: %v", err)
	}

	shutdown()
	restarted, _ := runMCPFixtureCLI(t, ctx, executable, workspace, state, options...)
	second := api.NewClient(restarted, token, nil)
	replayed, err := second.Start(ctx, start)
	if err != nil || replayed.ID != run.ID || replayed.Status != "succeeded" {
		t.Fatalf("read the exact run after listener restart: %+v, %v", replayed, err)
	}
	report, err := second.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: run.ID, Path: "result.txt"})
	if err != nil || !report.Done || string(report.Data) != "reviewed-fixture" {
		t.Fatalf("read retained embedded test artifact: %+v, %v", report, err)
	}
	_, err = api.NewClient(restarted, operatorToken, nil).Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
}

func configureMCPEmbeddedTestPairedFixture(t *testing.T, ctx context.Context, executable string) (contract.FeatureTarget, []string) {
	t.Helper()
	config := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 20}}
	// Leave the paired worker with an unrelated grant so the local request
	// could not have succeeded if it had reached the configured broker.
	grants := []contract.AccessGrant{{Feature: "workflows.run", Bundles: []string{strings.Repeat("a", 64)}}}
	state := startMCPPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), executable, config, grants)
	client, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()

	for {
		catalog, err := client.FeatureCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalog) == 1 {
			target := catalog[0].Target
			return target, []string{"--workflow-broker-state", state, "--workflow-worker", target.Node,
				"--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation}
		}
		waitForMCPFixture(t, ctx)
	}
}
