//go:build linux

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPEmbeddedPackageWorkflowRetainsApprovedDependencies(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	t.Run("embedded only", func(t *testing.T) {
		verifyEmbeddedPackageDelivery(t, executable, false)
	})
	t.Run("configured broker also present", func(t *testing.T) {
		verifyEmbeddedPackageDelivery(t, executable, true)
	})
}

func verifyEmbeddedPackageDelivery(t *testing.T, executable string, configuredBroker bool) {
	t.Helper()
	const callerToken = "fixture-embedded-package-caller-00000000"
	const operatorToken = "fixture-embedded-package-operator-000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()

	parent, child := t.TempDir(), t.TempDir()
	writeMCPPackageWorkflowFile(t, parent, "package.yml", "kind: workflow\nname: fixture\nversion: 1.0.0\nrequires_resolvers: [dep-local]\n")
	writeMCPPackageWorkflowFile(t, parent, "config.yml", "name: fixture\nimports: [steps.yml]\n")
	writeMCPPackageWorkflowFile(t, parent, "steps.yml", "steps:\n  - kind: host\n    run: scripts/dep-local/report.sh\n")
	writeMCPPackageWorkflowFile(t, child, "package.yml", "kind: resolver\nname: dep-local\nversion: 1.0.0\n")
	writeMCPPackageWorkflowFile(t, child, "profile", "# local fixture resolver\n")
	writeMCPPackageWorkflowFile(t, child, "assets/scripts/report.sh", `#!/bin/sh
set -eu
test -z "${DOCKPIPE_MCP_TOKEN:-}${DOCKPIPE_MCP_OPERATOR_TOKEN:-}"
echo embedded-reviewed-package > "$DOCKPIPE_WORKDIR/report.txt"
cat "$DOCKPIPE_WORKDIR/report.txt"
`)
	archive := writeReviewedWorkflowArchive(t, global, parent, "fixture")
	dependency := writeReviewedFixtureArchive(t, global, child, "resolver", "dep-local")
	workspace := t.TempDir()
	writeMCPPackageWorkflowFile(t, workspace, "capabilities.json", `{"enable":["workflows.run"]}`)
	var paired contract.FeatureTarget
	var options []string
	if configuredBroker {
		paired, options = configureMCPEmbeddedTestPairedFixture(t, ctx, executable)
	}
	state := filepath.Join(t.TempDir(), "run-store")
	base, shutdown := runMCPFixtureCLI(t, ctx, executable, workspace, state, options...)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()

	selection := api.PackageWorkflowRunRequest{Archive: archive.Archive, Entry: "workflows/fixture/config.yml", Target: "host"}
	_, err := caller.PreparePackageWorkflow(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	selection.Artifacts = []string{"report.txt"}
	selection.Dependencies = []contract.PackageArchiveSelection{dependency}
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.workflow.package.prepare_run", selection).Result
	restReview, err := caller.PreparePackageWorkflow(ctx, selection)
	if err != nil || review.RevisionID == "" || restReview.RevisionID != review.RevisionID {
		t.Fatalf("MCP and REST did not prepare the same package: %+v / %+v, %v", review, restReview, err)
	}
	revision, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || revision.WorkspaceDelivery == nil || revision.Worker.Fingerprint == "" || revision.Worker.Fingerprint == paired.Fingerprint ||
		revision.WorkspaceDelivery.Bundle.PackageDependencyDigests["dep-local"] != dependency.SHA256 {
		t.Fatalf("review did not bind the embedded worker and dependency: %+v, %v", revision, err)
	}

	start := api.StartRequest{Target: "local", RevisionID: review.RevisionID, IdempotencyKey: "embedded-package"}
	_, err = caller.Start(ctx, start)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	start.ApprovalID = approval.ID
	wrongTarget := start
	wrongTarget.Target = "paired"
	_, err = caller.Start(ctx, wrongTarget)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	writeMCPPackageWorkflowFile(t, child, "assets/scripts/report.sh", "#!/bin/sh\nexit 83\n")
	writeReviewedFixtureArchive(t, global, child, "resolver", "dep-local")
	_, err = caller.PreparePackageWorkflow(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)

	run := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", start)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	result := waitMCPRun(t, ctx, caller, run.ID)
	if result.Status != "succeeded" || !strings.Contains(result.Output, "embedded-reviewed-package") {
		t.Fatalf("embedded worker did not execute the retained dependency: %+v", result)
	}
	job, err := caller.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.Target.Fingerprint != revision.Worker.Fingerprint || job.BundleHash != revision.WorkspaceDelivery.BundleDigest || job.RequestedBy == "" {
		t.Fatalf("embedded package run did not reach the signed shared monitor: %+v, %v", job, err)
	}
	if job.Result == nil || job.Result.Log != "" || len(job.Result.Artifacts) != 0 || job.ResultHash == "" {
		t.Fatalf("signed monitor summary lost result identity or included result payload: %+v", job)
	}
	if _, err := os.Stat(filepath.Join(workspace, "report.txt")); !os.IsNotExist(err) {
		t.Fatalf("staged package output appeared in the live workspace: %v", err)
	}

	shutdown()
	restarted, _ := runMCPFixtureCLI(t, ctx, executable, workspace, state, options...)
	second := api.NewClient(restarted, callerToken, nil)
	replayed, err := second.Start(ctx, start)
	if err != nil || replayed.ID != run.ID || replayed.Status != "succeeded" {
		t.Fatalf("listener restart changed the completed run: %+v, %v", replayed, err)
	}
	restored, err := second.MonitorRunSummary(ctx, run.ID)
	if err != nil || !reflect.DeepEqual(restored, job) {
		t.Fatalf("listener restart changed the signed monitor summary: %+v, %v", restored, err)
	}
	reconnected := connectWorkflowMCP(t, ctx, restarted, callerToken)
	defer reconnected.Close()
	summary := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, reconnected, "dockpipe.run.monitor",
		api.MonitorRunRequest{RunID: run.ID, Summary: true}).Result
	if !reflect.DeepEqual(summary, job) {
		t.Fatalf("MCP returned a different retained monitor summary: %+v", summary)
	}
	artifact, err := second.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: run.ID, Path: "report.txt"})
	if err != nil || !artifact.Done || string(artifact.Data) != "embedded-reviewed-package\n" {
		t.Fatalf("embedded package artifact did not survive restart: %+v, %v", artifact, err)
	}
}
