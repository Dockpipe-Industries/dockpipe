//go:build linux

package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/packagebuild"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPairedPackageWorkflowRetainsReviewedArchive(t *testing.T) {
	t.Run("source imports", func(t *testing.T) {
		verifyMCPPairedPackageWorkflow(t, false)
	})
	t.Run("compiled runtime policy", func(t *testing.T) {
		verifyMCPPairedPackageWorkflow(t, true)
	})
}

func verifyMCPPairedPackageWorkflow(t *testing.T, compiledPackage bool) {
	t.Helper()
	const callerToken = "fixture-paired-package-caller-000000000"
	const operatorToken = "fixture-paired-package-operator-0000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	project := t.TempDir()
	source := filepath.Join(project, "workflows", "fixture")
	writeMCPPackageWorkflowFile(t, source, "package.yml", "schema: 1\nkind: workflow\nname: fixture\nversion: 1.0.0\n")
	const steps = `steps:
  - kind: host
    cmd: '"$DOCKPIPE_WORKFLOW_DIR/assets/scripts/report.sh"'
`
	if compiledPackage {
		writeMCPPackageWorkflowFile(t, source, "config.yml", "name: fixture\n"+steps)
	} else {
		writeMCPPackageWorkflowFile(t, source, "config.yml", "name: paired-package\nimports: [steps.yml]\n")
		writeMCPPackageWorkflowFile(t, source, "steps.yml", steps)
	}
	const script = "assets/scripts/report.sh"
	const original = "#!/bin/sh\ncat \"$DOCKPIPE_WORKFLOW_DIR/assets/message.txt\" > \"$DOCKPIPE_WORKDIR/report.txt\"\ncat \"$DOCKPIPE_WORKDIR/report.txt\"\n"
	writeMCPPackageWorkflowFile(t, source, script, original)
	writeMCPPackageWorkflowFile(t, source, "assets/message.txt", "reviewed package asset")

	archive := filepath.Join(global, "packages", "workflows", "dockpipe-workflow-fixture-1.0.0.tar.gz")
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	build := func() string {
		t.Helper()
		if !compiledPackage {
			digest, err := packagebuild.WriteDirTarGzWithPrefix(source, archive, "workflows/fixture")
			if err != nil {
				t.Fatal(err)
			}
			return digest
		}

		if err := cmdPackage([]string{"compile", "workflow", "--workdir", project, "--from", source, "--force"}); err != nil {
			t.Fatal(err)
		}
		compiled := filepath.Join(project, infrastructure.DockpipeDirRel, "internal", "packages", "workflows", filepath.Base(archive))
		data, err := os.ReadFile(compiled)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archive, data, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	digest := build()
	const entry = "workflows/fixture/config.yml"
	manifestPath := path.Join(path.Dir(entry), domain.RuntimeManifestDirName, domain.RuntimeManifestFileName)
	var manifest []byte
	if compiledPackage {
		var err error
		manifest, err = packagebuild.ReadFileFromTarGz(archive, manifestPath)
		if err != nil {
			t.Fatal(err)
		}
	}
	artifacts := []string{"report.txt"}
	var bundleDigest string
	err := infrastructure.WithReviewedUserPackageWorkflow(ctx, archive, entry, digest, func(root, _, _ string, _ *domain.Workflow) error {
		bundle, err := infrastructure.CaptureReviewedPackageDelivery(ctx, root, entry, artifacts)
		if err != nil {
			return err
		}
		bundleDigest, err = bundle.Digest()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	worker := contract.WorkerConfig{Delivery: &contract.DeliveryPermission{TimeoutSeconds: 15}}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Bundles: []string{bundleDigest}}}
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
	writeMCPPackageWorkflowFile(t, workspace, "capabilities.json", `{"enable":["workflows.run"]}`)
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows",
		"--capabilities-file", filepath.Join(workspace, "capabilities.json"), "--workflow-broker-state", state,
		"--workflow-worker", target.Node, "--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()
	operator := api.NewClient(base, operatorToken, nil)
	caller := api.NewClient(base, callerToken, nil)
	selection := api.PackageWorkflowRunRequest{Archive: archive, Entry: entry, ArchiveSHA256: digest, Target: "paired", Artifacts: artifacts}
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.workflow.package.prepare_run", selection).Result
	fromREST, err := caller.PreparePackageWorkflow(ctx, selection)
	if err != nil || review.RevisionID == "" || review.RevisionID != fromREST.RevisionID {
		t.Fatalf("MCP and REST did not bind the same archive delivery: %+v / %+v, %v", review, fromREST, err)
	}
	stored, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || stored.WorkspaceDelivery == nil || stored.WorkspaceDelivery.SourceDigest != digest ||
		stored.WorkspaceDelivery.BundleDigest != bundleDigest || stored.Worker.Fingerprint != target.Fingerprint {
		t.Fatalf("operator review omitted the archive, bundle, or exact target: %+v, %v", stored, err)
	}
	retainedManifest := false
	for _, file := range stored.WorkspaceDelivery.Bundle.Files {
		if file.Path == "workflows/fixture/"+script && (!file.Executable || string(file.Data) != original) {
			t.Fatalf("review lost the packaged script or its executable mode: %+v", file)
		}
		if file.Path == manifestPath {
			retainedManifest = !file.Executable && string(file.Data) == string(manifest)
		}
	}
	if stored.WorkspaceDelivery.Bundle.PackageRuntimeArtifacts != compiledPackage || retainedManifest != compiledPackage {
		t.Fatal("operator review did not match the presence of a generated policy manifest")
	}

	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	writeMCPPackageWorkflowFile(t, source, "assets/message.txt", "replacement package asset")
	build()
	_, err = caller.PreparePackageWorkflow(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)

	run := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", api.StartRequest{
		RevisionID: review.RevisionID, Target: "paired", ApprovalID: approval.ID, IdempotencyKey: "paired-package",
	})
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := api.NewClient(base, callerToken, nil)
	result := waitMCPRun(t, ctx, second, run.ID)
	if result.Status != "succeeded" || !strings.Contains(result.Output, "reviewed package asset") || strings.Contains(result.Output, "replacement package asset") {
		t.Fatalf("paired worker did not execute the retained archive bytes: %+v", result)
	}
	if compiledPackage && !strings.Contains(result.Output, "policy source:") {
		t.Fatalf("paired worker did not load the compiled workflow policy: %+v", result)
	}
	artifact, err := second.ReadRunArtifact(ctx, api.RemoteArtifactRequest{ID: run.ID, Path: "report.txt"})
	if err != nil || !artifact.Done || string(artifact.Data) != "reviewed package asset" {
		t.Fatalf("package did not publish the reviewed artifact after reconnect: %+v, %v", artifact, err)
	}
	job, err := second.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.BundleHash != bundleDigest || job.Target != target || job.RequestedBy == "" {
		t.Fatalf("package did not run through the exact signed worker monitor: %+v, %v", job, err)
	}
}
