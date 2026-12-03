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

	"dockpipe/src/lib/application/internal/remotecmd"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPairedWorkflowTestRunsApprovedSource(t *testing.T) {
	const callerToken = "fixture-paired-test-caller-000000000000"
	const operatorToken = "fixture-paired-test-operator-0000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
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
	const workflow = "workflows/smoke/config.yml"
	const script = "workflows/smoke/tests/run.sh"
	const source = `#!/bin/sh
set -eu
test "$DOCKPIPE_WORKFLOW_NAME" = smoke
test "$DOCKPIPE_WORKFLOW_TEST" = 1
test "$DOCKPIPE_WORKFLOW_TEST_SCRIPT" = tests/run.sh
test -f "$DOCKPIPE_WORKFLOW_CONFIG"
cat fixture.txt > "$DOCKPIPE_WORKDIR/result.txt"
echo reviewed-test-success
`
	const fixture = "workflows/smoke/fixture.txt"
	write(workflow, "name: smoke\nsteps: [{kind: host, cmd: 'exit 19'}]\n")
	write(script, source)
	write(fixture, "reviewed-data")
	write("capabilities.json", `{"enable":["workflows.read","workflows.run"]}`)
	files := []contract.BundleFileSelection{{Path: fixture}}
	artifacts := []string{"result.txt"}
	bundle, sourceDigest, err := infrastructure.CaptureWorkspaceWorkflowBundle(workspace, workflow, infrastructure.WorkspaceDeliverySelection{
		Files: append([]contract.BundleFileSelection{{Path: script}}, files...), Artifacts: artifacts,
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle.TestScript = script
	bundleDigest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	worker := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 20}}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Bundles: []string{bundleDigest}}}
	state := startMCPPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), pairedCLIWorkerExecutable(t), worker, grants)
	scoped, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.HTTP.CloseIdleConnections()
	var target contract.FeatureTarget
	for target.Node == "" {
		catalog, err := scoped.FeatureCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalog) == 1 {
			target = catalog[0].Target
			break
		}
		waitForMCPFixture(t, ctx)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file",
		filepath.Join(workspace, "capabilities.json"), "--workflow-broker-state", state, "--workflow-worker", target.Node,
		"--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	input := api.WorkspaceWorkflowTestRunRequest{Name: "smoke", Digest: sourceDigest, Files: files, Artifacts: artifacts}
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.workflow.workspace.prepare_test", input).Result
	rest, err := caller.PrepareWorkspaceWorkflowTest(ctx, input)
	if err != nil || review.RevisionID == "" || rest.RevisionID != review.RevisionID {
		t.Fatalf("prepared test differs across clients: MCP=%+v REST=%+v %v", review, rest, err)
	}

	start := api.StartRequest{RevisionID: review.RevisionID, Target: "paired", IdempotencyKey: "approved-paired-test"}
	_, err = caller.Start(ctx, start)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	retained, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || retained.WorkspaceDelivery == nil || retained.WorkspaceDelivery.BundleDigest != bundleDigest ||
		retained.WorkspaceDelivery.Bundle.TestScript != script || retained.Worker.Fingerprint != target.Fingerprint ||
		!slices.ContainsFunc(retained.WorkspaceDelivery.Bundle.Files, func(file contract.BundleFile) bool {
			return file.Path == script && string(file.Data) == source
		}) {
		t.Fatal("operator review did not retain the exact paired test bytes and worker")
	}
	plan, err := operator.WorkflowPlan(ctx, review.RevisionID)
	if err != nil || plan.TestScript != script || len(plan.Steps) != 0 {
		t.Fatalf("operator plan did not identify the test entrypoint: %+v, %v", plan, err)
	}

	write(script, "exit 83\n")
	write(fixture, "unreviewed-data")
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	start.ApprovalID = approval.ID
	run := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", start)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	result := waitMCPRun(t, ctx, caller, run.ID)
	if result.Status != "succeeded" || !strings.Contains(result.Output, "reviewed-test-success") {
		t.Fatalf("worker did not execute the approved test script: %+v", result)
	}
	summary, err := caller.MonitorRunSummary(ctx, run.ID)
	if err != nil || summary.Target != target || summary.BundleHash != bundleDigest {
		t.Fatalf("shared monitor did not identify the exact test job: %+v, %v", summary, err)
	}
	artifact, err := caller.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: run.ID, Path: "result.txt"})
	if err != nil || !artifact.Done || string(artifact.Data) != "reviewed-data" {
		t.Fatalf("approved test did not retain its original fixture in the result: %+v, %v", artifact, err)
	}
}
