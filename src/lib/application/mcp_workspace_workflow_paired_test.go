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

func TestMCPWorkspaceWorkflowDeliversReviewedImports(t *testing.T) {
	const callerToken = "fixture-paired-workflow-caller-000000000"
	const operatorToken = "fixture-paired-workflow-operator-0000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)

	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	workspace := t.TempDir()
	const entry = "fixture/config.yml"
	const imports = "fixture/steps.yml"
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
	write("capabilities.json", `{"enable":["workflows.read","workflows.run"]}`)
	write(entry, "name: paired-saved-fixture\nimports: [steps.yml]\n")
	write(imports, "steps: [{id: imported, kind: host, cmd: 'echo reviewed-paired-source'}]\n")
	expectedBundle, sourceDigest, err := infrastructure.CaptureWorkspaceWorkflowBundle(workspace, entry, nil)
	if err != nil {
		t.Fatal(err)
	}
	bundleDigest, err := expectedBundle.Digest()
	if err != nil {
		t.Fatal(err)
	}

	worker := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 30}}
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

	store := filepath.Join(t.TempDir(), "run-store")
	args := []string{"--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file",
		filepath.Join(workspace, "capabilities.json"), "--run-store", store, "--workflow-broker-state", state,
		"--workflow-worker", target.Node, "--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation}
	base, shutdown := startWorkflowMCPTestServer(t, ctx, args...)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	request := api.WorkspaceWorkflowRunRequest{Path: entry, Digest: sourceDigest, Target: "paired"}
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.workflow.workspace.prepare_run", request).Result
	if review.RevisionID == "" || len(review.Diagnostics) != 0 {
		t.Fatalf("paired workspace preparation failed: %+v", review)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	shutdown()

	write(imports, "steps: [{id: modified, kind: host, cmd: 'echo unreviewed-paired-source'}]\n")
	restarted, _ := startWorkflowMCPTestServer(t, ctx, args...)
	sdk := api.NewClient(restarted, callerToken, nil)
	operator := api.NewClient(restarted, operatorToken, nil)
	_, err = sdk.PrepareWorkspaceWorkflow(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	stored, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || stored.WorkspaceDelivery == nil || stored.WorkspaceDelivery.BundleDigest != bundleDigest ||
		stored.WorkspaceDelivery.SourceDigest != sourceDigest || stored.Worker.Fingerprint != target.Fingerprint {
		t.Fatalf("retained review did not bind the exact bundle and worker: %+v, %v", stored, err)
	}
	plan, err := operator.WorkflowPlan(ctx, review.RevisionID)
	if err != nil || len(plan.Steps) != 1 || plan.Steps[0].ID != "imported" || plan.Worker != stored.Worker {
		t.Fatalf("retained plan read live sources or changed target: %+v, %v", plan, err)
	}

	unapproved := api.StartRequest{RevisionID: review.RevisionID, Target: "paired", IdempotencyKey: "paired-source"}
	_, err = sdk.Start(ctx, unapproved)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	approve := func(review api.Validation, key string) api.StartRequest {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return api.StartRequest{RevisionID: review.RevisionID, Target: "paired", ApprovalID: approval.ID, IdempotencyKey: key}
	}
	approved := approve(review, "paired-source")
	wrongTarget := approved
	wrongTarget.Target = "local"
	_, err = sdk.Start(ctx, wrongTarget)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)

	second := connectWorkflowMCP(t, ctx, restarted, callerToken)
	defer second.Close()
	run := callWorkflowMCP[api.Run](t, ctx, second, "dockpipe.workflow.run", approved)
	result := waitMCPRun(t, ctx, sdk, run.ID)
	if result.Status != "succeeded" || !strings.Contains(result.Output, "reviewed-paired-source") || strings.Contains(result.Output, "unreviewed-paired-source") {
		t.Fatalf("paired worker did not execute the retained sources: %+v", result)
	}
	job, err := sdk.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.Target != target || job.BundleHash != bundleDigest || job.RequestedBy == "" {
		t.Fatalf("paired activity did not retain the submitted job identity: %+v, %v", job, err)
	}

	changed, err := sdk.ValidateWorkspaceWorkflow(ctx, api.WorkspaceWorkflowRequest{Path: entry})
	if err != nil || changed.Digest == "" || changed.Digest == sourceDigest ||
		!slices.ContainsFunc(changed.Steps, func(step api.WorkflowPlanStep) bool { return step.ID == "modified" }) {
		t.Fatalf("could not validate the changed workflow: %+v, %v", changed, err)
	}
	request.Digest = changed.Digest
	changedReview, err := sdk.PrepareWorkspaceWorkflow(ctx, request)
	if err != nil || changedReview.RevisionID == "" || changedReview.RevisionID == review.RevisionID {
		t.Fatalf("changed source did not produce a separate review: %+v, %v", changedReview, err)
	}
	denied, err := sdk.Start(ctx, approve(changedReview, "ungranted-paired-source"))
	if err != nil {
		t.Fatal(err)
	}
	if result := waitMCPRun(t, ctx, sdk, denied.ID); result.Status != "failed" || !strings.Contains(result.FailureReason, "denied") {
		t.Fatalf("operator approval bypassed the exact broker bundle grant: %+v", result)
	}
}
