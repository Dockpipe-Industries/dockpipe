//go:build linux

package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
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

func TestRESTPairedPackageWorkflowRetainsReviewedArchive(t *testing.T) {
	t.Run("source imports", func(t *testing.T) {
		verifyRESTPairedPackageWorkflow(t, false, false, "")
	})
	t.Run("compiled runtime policy", func(t *testing.T) {
		verifyRESTPairedPackageWorkflow(t, true, false, "")
	})
	t.Run("transitive dependencies", func(t *testing.T) {
		verifyRESTPairedPackageWorkflow(t, false, true, "")
	})
	t.Run("compiled container step", func(t *testing.T) {
		image := os.Getenv("DOCKPIPE_TEST_PACKAGE_IMAGE")
		if image == "" {
			t.Skip("set DOCKPIPE_TEST_PACKAGE_IMAGE to a cached Linux image reference pinned by digest")
		}
		reference, digest, pinned := strings.Cut(image, "@sha256:")
		if reference == "" || !pinned || !validReviewedWorkspaceWorkflowDigest(digest) || strings.ContainsAny(reference, " \t\n\r") {
			t.Fatal("the fixture requires a digest-pinned cached image reference")
		}
		verifyRESTPairedPackageWorkflow(t, true, false, image)
	})
}

func verifyRESTPairedPackageWorkflow(t *testing.T, compiledPackage, withDependencies bool, containerImage string) {
	t.Helper()
	const callerToken = "fixture-paired-package-caller-000000000"
	const operatorToken = "fixture-paired-package-operator-0000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	project := t.TempDir()
	source := filepath.Join(project, "workflows", "fixture")
	packageManifest := "schema: 1\nkind: workflow\nname: fixture\nversion: 1.0.0\n"
	const steps = `steps:
  - kind: host
    cmd: '"$DOCKPIPE_WORKFLOW_DIR/assets/scripts/report.sh"'
`
	var dependencies []contract.PackageArchiveSelection
	var replaceDependency func() contract.PackageArchiveSelection
	if withDependencies {
		packageManifest += "depends: [dep-helper]\n"
		helper := filepath.Join(project, "workflows", "dep-helper")
		leaf := filepath.Join(project, "workflows", "dep-leaf")
		resolver := filepath.Join(project, "resolvers", "fixture-tools")
		writeRESTPackageWorkflowFile(t, helper, "package.yml", "schema: 1\nkind: workflow\nname: dep-helper\nversion: 1.0.0\ndepends: [dep-leaf]\n")
		writeRESTPackageWorkflowFile(t, helper, "config.yml", "name: dep-helper\nnamespace: fixture-dependencies\nsteps:\n  - workflow: dep-leaf\n    package: fixture-dependencies\n")
		writeRESTPackageWorkflowFile(t, leaf, "package.yml", "schema: 1\nkind: workflow\nname: dep-leaf\nversion: 1.0.0\nrequires_resolvers: [fixture-tools]\n")
		writeRESTPackageWorkflowFile(t, leaf, "config.yml", "name: dep-leaf\nnamespace: fixture-dependencies\nsteps:\n  - kind: host\n    run: scripts/fixture-tools/report.sh\n")
		writeRESTPackageWorkflowFile(t, resolver, "package.yml", "schema: 1\nkind: resolver\nname: fixture-tools\nversion: 1.0.0\n")
		writeRESTPackageWorkflowFile(t, resolver, "profile", "# resolver fixture\n")
		writeRESTPackageWorkflowFile(t, resolver, "assets/scripts/report.sh", "#!/bin/sh\necho reviewed-transitive-resolver\n")
		helperSelection := writeReviewedWorkflowArchive(t, global, helper, "dep-helper")
		leafSelection := writeReviewedWorkflowArchive(t, global, leaf, "dep-leaf")
		resolverSelection := writeReviewedFixtureArchive(t, global, resolver, "resolver", "fixture-tools")
		dependencies = []contract.PackageArchiveSelection{leafSelection, helperSelection, resolverSelection}
		replaceDependency = func() contract.PackageArchiveSelection {
			writeRESTPackageWorkflowFile(t, resolver, "assets/scripts/report.sh", "#!/bin/sh\necho replacement-transitive-resolver\n")
			return writeReviewedFixtureArchive(t, global, resolver, "resolver", "fixture-tools")
		}
	}
	if containerImage != "" {
		packageManifest += fmt.Sprintf("image:\n  source: registry\n  ref: %q\n  pull_policy: never\n", containerImage)
	}
	writeRESTPackageWorkflowFile(t, source, "package.yml", packageManifest)
	if compiledPackage {
		workflowSteps := steps
		if containerImage != "" {
			workflowSteps += `  - id: offline-fixture
    cmd: >-
      sh -c 'test -f /.dockerenv && echo staged-native-container'
`
		}
		writeRESTPackageWorkflowFile(t, source, "config.yml", "name: fixture\n"+workflowSteps)
	} else {
		writeRESTPackageWorkflowFile(t, source, "config.yml", "name: paired-package\nimports: [steps.yml]\n")
		workflowSteps := steps
		if withDependencies {
			workflowSteps += "  - workflow: dep-helper\n    package: fixture-dependencies\n"
		}
		writeRESTPackageWorkflowFile(t, source, "steps.yml", workflowSteps)
	}
	const script = "assets/scripts/report.sh"
	const original = "#!/bin/sh\ncat \"$DOCKPIPE_WORKFLOW_DIR/assets/message.txt\" > \"$DOCKPIPE_WORKDIR/report.txt\"\ncat \"$DOCKPIPE_WORKDIR/report.txt\"\n"
	writeRESTPackageWorkflowFile(t, source, script, original)
	writeRESTPackageWorkflowFile(t, source, "assets/message.txt", "reviewed package asset")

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
		bundle, err := infrastructure.CaptureReviewedPackageDelivery(ctx, root, entry, artifacts, dependencies)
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
	capabilities := writeRESTCapabilityConfig(t, `{"enable":["workflows.run"]}`)
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows",
		"--capabilities-file", capabilities, "--workflow-broker-state", state,
		"--workflow-worker", target.Node, "--workflow-worker-fingerprint", target.Fingerprint, "--workflow-worker-generation", target.Generation)
	first := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	caller := api.NewClient(base, callerToken, nil)
	selection := api.PackageWorkflowRunRequest{Archive: archive, Entry: entry, ArchiveSHA256: digest, Target: "paired", Artifacts: artifacts, Dependencies: dependencies}
	if withDependencies {
		missing := selection
		missing.Dependencies = dependencies[:2]
		_, err := caller.PreparePackageWorkflow(ctx, missing)
		requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	}
	review := callWorkflowCapability[api.Validation](t, ctx, first, "dockpipe.workflow.package.prepare_run", selection)
	fromREST, err := caller.PreparePackageWorkflow(ctx, selection)
	if err != nil || review.RevisionID == "" || review.RevisionID != fromREST.RevisionID {
		t.Fatalf("raw and typed REST did not bind the same archive delivery: %+v / %+v, %v", review, fromREST, err)
	}
	if withDependencies {
		byPath := selection
		byPath.Dependencies = []contract.PackageArchiveSelection{
			{Archive: dependencies[2].Archive}, {Archive: dependencies[1].Archive}, {Archive: dependencies[0].Archive},
		}
		resolved, err := caller.PreparePackageWorkflow(ctx, byPath)
		if err != nil || resolved.RevisionID != fromREST.RevisionID {
			t.Fatalf("archive path selection did not bind the same dependency closure: %+v, %v", resolved, err)
		}
	}
	stored, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || stored.WorkspaceDelivery == nil || stored.WorkspaceDelivery.SourceDigest != digest ||
		stored.WorkspaceDelivery.BundleDigest != bundleDigest || stored.Worker.Fingerprint != target.Fingerprint {
		t.Fatalf("operator review omitted the archive, bundle, or exact target: %+v, %v", stored, err)
	}
	if !slices.ContainsFunc(stored.WorkspaceDelivery.Bundle.Files, func(file contract.BundleFile) bool {
		return file.Path == "workflows/fixture/"+script && file.Executable && string(file.Data) == original
	}) {
		t.Fatal("operator review did not include the packaged script and its executable mode")
	}
	bundle := stored.WorkspaceDelivery.Bundle
	manifestIndex := slices.IndexFunc(bundle.Files, func(file contract.BundleFile) bool {
		return file.Path == manifestPath
	})
	if bundle.PackageRuntimeArtifacts != compiledPackage || (manifestIndex >= 0) != compiledPackage {
		t.Fatal("operator review did not match the presence of a generated policy manifest")
	}
	if compiledPackage {
		file := bundle.Files[manifestIndex]
		if file.Executable || !bytes.Equal(file.Data, manifest) {
			t.Fatal("operator review changed the generated policy manifest contents or executable mode")
		}
	}
	if containerImage != "" {
		for _, relative := range []string{domain.RuntimeManifestPathForStep("offline-fixture"), domain.ImageArtifactPathForStep("offline-fixture")} {
			member := path.Join(path.Dir(entry), domain.RuntimeManifestDirName, relative)
			found := false
			for _, file := range stored.WorkspaceDelivery.Bundle.Files {
				if file.Path == member && !file.Executable && strings.Contains(string(file.Data), containerImage) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("operator review did not bind compiled step metadata %s", member)
			}
		}
	}
	if withDependencies {
		digests := stored.WorkspaceDelivery.Bundle.PackageDependencyDigests
		if digests["dep-leaf"] != dependencies[0].SHA256 || digests["dep-helper"] != dependencies[1].SHA256 ||
			digests["fixture-tools"] != dependencies[2].SHA256 {
			t.Fatalf("review did not include the transitive archive identities: %v", digests)
		}
	}

	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	if withDependencies {
		replacement := replaceDependency()
		_, err := caller.PreparePackageWorkflow(ctx, selection)
		requireWorkflowHTTPStatus(t, err, http.StatusConflict)

		selection.Dependencies = slices.Clone(selection.Dependencies)
		selection.Dependencies[2] = replacement
		updated, err := caller.PreparePackageWorkflow(ctx, selection)
		if err != nil || updated.RevisionID == "" || updated.RevisionID == review.RevisionID || len(updated.Diagnostics) != 0 {
			t.Fatalf("could not prepare the original archive with the updated resolver digest: %+v, %v", updated, err)
		}
		updatedRevision, err := operator.Revision(ctx, updated.RevisionID)
		if err != nil || updatedRevision.WorkspaceDelivery == nil || updatedRevision.WorkspaceDelivery.Bundle.PackageDependencyDigests["fixture-tools"] != replacement.SHA256 {
			t.Fatalf("updated revision did not bind the replacement resolver: %+v, %v", updatedRevision, err)
		}
	}
	writeRESTPackageWorkflowFile(t, source, "assets/message.txt", "replacement package asset")
	build()
	_, err = caller.PreparePackageWorkflow(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)

	run, runErr := first.Start(ctx, api.StartRequest{
		RevisionID: review.RevisionID, Target: "paired", ApprovalID: approval.ID, IdempotencyKey: "paired-package",
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	second := api.NewClient(base, callerToken, nil)
	result := waitRESTRun(t, ctx, second, run.ID)
	if result.Status != "succeeded" || !strings.Contains(result.Output, "reviewed package asset") || strings.Contains(result.Output, "replacement package asset") {
		t.Fatalf("paired worker did not execute the retained archive bytes: %+v", result)
	}
	if compiledPackage && !strings.Contains(result.Output, "policy source:") {
		t.Fatalf("paired worker did not load the compiled workflow policy: %+v", result)
	}
	if containerImage != "" && (!strings.Contains(result.Output, "staged-native-container") ||
		!strings.Contains(result.Output, "using local registry image "+containerImage)) {
		t.Fatalf("worker did not run the compiled step with the reviewed image: %+v", result)
	}
	if withDependencies && (!strings.Contains(result.Output, "reviewed-transitive-resolver") || strings.Contains(result.Output, "replacement-transitive-resolver")) {
		t.Fatalf("worker did not execute the reviewed transitive resolver: %+v", result)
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
