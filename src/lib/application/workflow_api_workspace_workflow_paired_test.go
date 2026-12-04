//go:build linux

package application

import (
	"context"
	"errors"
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

func TestRESTWorkspaceWorkflowDeliversReviewedImports(t *testing.T) {
	const callerToken = "fixture-paired-workflow-caller-000000000"
	const operatorToken = "fixture-paired-workflow-operator-0000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)

	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	parent := t.TempDir()
	workspace := filepath.Join(parent, "workspace")
	const entry = "fixture/config.yml"
	const imports = "fixture/steps.yml"
	const script = "fixture/reviewed.sh"
	const reviewedScript = `#!/bin/sh
echo reviewed-paired-source
printf reviewed-artifact > "$DOCKPIPE_WORKDIR/report.txt"
`
	artifacts := []string{"report.txt"}
	const reviewedImport = `steps:
  - id: imported
    kind: host
    cmd: '"$DOCKPIPE_WORKDIR/fixture/reviewed.sh"'
`
	files := []contract.BundleFileSelection{{Path: script, Executable: true}}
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
	write(imports, reviewedImport)
	write(script, reviewedScript)
	expectedBundle, sourceDigest, err := infrastructure.CaptureWorkspaceWorkflowBundle(workspace, entry, infrastructure.WorkspaceDeliverySelection{Files: files, Artifacts: artifacts})
	if err != nil {
		t.Fatal(err)
	}
	bundleDigest, err := expectedBundle.Digest()
	if err != nil {
		t.Fatal(err)
	}

	worker := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 30}}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Bundles: []string{bundleDigest}}}
	state := startPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), pairedCLIWorkerExecutable(t), worker, grants)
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
		waitForRESTFixture(t, ctx)
	}

	store := filepath.Join(t.TempDir(), "run-store")
	args := []string{"--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file",
		filepath.Join(workspace, "capabilities.json"), "--run-store", store, "--workflow-broker-state", state,
		"--workflow-worker", target.Node, "--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation}
	base, shutdown := startWorkflowAPITestServer(t, ctx, args...)
	first := api.NewClient(base, callerToken, nil)
	request := api.WorkspaceWorkflowRunRequest{Path: entry, Digest: sourceDigest, Target: "paired", Files: files, Artifacts: artifacts}
	review := callWorkflowCapability[api.Validation](t, ctx, first, "dockpipe.workflow.workspace.prepare_run", request)
	if review.RevisionID == "" || len(review.Diagnostics) != 0 {
		t.Fatalf("paired workspace preparation failed: %+v", review)
	}
	shutdown()

	write(script, "#!/bin/sh\necho unreviewed-paired-source\n")
	write(imports, "steps: [{id: modified, kind: host, cmd: 'echo unreviewed-paired-import'}]\n")
	restarted, _ := startWorkflowAPITestServer(t, ctx, args...)
	sdk := api.NewClient(restarted, callerToken, nil)
	operator := api.NewClient(restarted, operatorToken, nil)
	_, err = sdk.PrepareWorkspaceWorkflow(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	stored, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || stored.WorkspaceDelivery == nil || stored.WorkspaceDelivery.BundleDigest != bundleDigest ||
		stored.WorkspaceDelivery.SourceDigest != sourceDigest || stored.Worker.Fingerprint != target.Fingerprint {
		t.Fatalf("retained review did not bind the exact bundle and worker: %+v, %v", stored, err)
	}
	if !slices.ContainsFunc(stored.WorkspaceDelivery.Bundle.Files, func(file contract.BundleFile) bool {
		return file.Path == script && file.Executable && string(file.Data) == reviewedScript
	}) {
		t.Fatal("retained review did not include the selected script and execution permission")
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

	second := api.NewClient(restarted, callerToken, nil)
	run, runErr := second.Start(ctx, approved)
	if runErr != nil {
		t.Fatal(runErr)
	}
	result := waitRESTRun(t, ctx, sdk, run.ID)
	if result.Status != "succeeded" || !strings.Contains(result.Output, "reviewed-paired-source") || strings.Contains(result.Output, "unreviewed-paired-source") {
		t.Fatalf("paired worker did not execute the retained sources: %+v", result)
	}
	job, err := sdk.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.Target != target || job.BundleHash != bundleDigest || job.RequestedBy == "" {
		t.Fatalf("paired activity did not retain the submitted job identity: %+v, %v", job, err)
	}

	report, err := sdk.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: run.ID, Path: "report.txt"})
	if err != nil || !report.Done || string(report.Data) != "reviewed-artifact" {
		t.Fatalf("reviewed supporting script did not publish the selected artifact: %+v, %v", report, err)
	}

	changed, err := sdk.ValidateWorkspaceWorkflow(ctx, api.WorkspaceWorkflowRequest{Path: entry})
	if err != nil || changed.Digest == "" || changed.Digest == sourceDigest ||
		!slices.ContainsFunc(changed.Steps, func(step api.WorkflowPlanStep) bool { return step.ID == "modified" }) {
		t.Fatalf("could not validate the changed workflow: %+v, %v", changed, err)
	}
	write(imports, reviewedImport)
	write("fixture/.env", "FIXTURE_VALUE=public\n")
	outside := filepath.Join(parent, "outside.sh")
	if err := os.WriteFile(outside, []byte("#!/bin/sh\necho outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "fixture", "outside.sh")); err != nil {
		t.Fatal(err)
	}
	for _, denial := range []struct {
		path       string
		diagnostic string
	}{
		{imports, "duplicate delivery file"},
		{"fixture/outside.sh", "read additional delivery file"},
		{"../outside.sh", "invalid additional delivery file path"},
		{"fixture/.env", "invalid additional delivery file path"},
	} {
		unsafe := request
		unsafe.Files = []contract.BundleFileSelection{{Path: denial.path}}
		_, err := sdk.PrepareWorkspaceWorkflow(ctx, unsafe)
		requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
		var failure *api.APIError
		if !errors.As(err, &failure) || !strings.Contains(failure.Message, denial.diagnostic) {
			t.Fatalf("supporting file %q missed the policy diagnostic %q: %v", denial.path, denial.diagnostic, err)
		}
	}
	changedReview, err := sdk.PrepareWorkspaceWorkflow(ctx, request)
	if err != nil || changedReview.RevisionID == "" || changedReview.RevisionID == review.RevisionID {
		t.Fatalf("changed supporting script did not produce a separate review: %+v, %v", changedReview, err)
	}
	denied, err := sdk.Start(ctx, approve(changedReview, "ungranted-paired-source"))
	if err != nil {
		t.Fatal(err)
	}
	if result := waitRESTRun(t, ctx, sdk, denied.ID); result.Status != "failed" || !strings.Contains(result.FailureReason, "denied") {
		t.Fatalf("operator approval bypassed the exact broker bundle grant: %+v", result)
	}
}
