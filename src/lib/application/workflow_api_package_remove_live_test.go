//go:build linux

package application

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTPackageRemovalWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-package-remove-caller-000000000"
	const operatorToken = "fixture-package-remove-operator-000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())

	workspace := t.TempDir()
	capabilities := writeRESTCapabilityConfig(t, `{"enable":["packages.remove"]}`)
	archive := filepath.Join(global, "packages", "workflows", "dockpipe-workflow-fixture-1.0.0.tar.gz")
	writeRESTPackageArchiveFixture(t, archive, "1.0.0", "Original archive")
	originalArchive, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	base, _ := runRESTFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"), capabilities)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := api.NewClient(base, callerToken, nil)

	input := api.PackageRemovalRequest{Path: archive}
	review := callWorkflowCapability[api.Validation](t, ctx, session, "dockpipe.package.prepare_remove", input)
	reviewAgain, err := caller.PreparePackageRemoval(ctx, input)
	if err != nil || review.RevisionID == "" || reviewAgain.RevisionID != review.RevisionID {
		t.Fatalf("raw and typed REST did not prepare the same archive: %+v, %+v, %v", review, reviewAgain, err)
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatal("preparing a review changed the package archive:", err)
	}
	_, err = caller.Start(ctx, api.StartRequest{RevisionID: review.RevisionID, Target: "local", IdempotencyKey: "unapproved"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	currentArchive, err := os.ReadFile(archive)
	if err != nil || !bytes.Equal(currentArchive, originalArchive) {
		t.Fatalf("unapproved removal changed the archive: %v", err)
	}

	approve := func(review api.Validation, key string) api.StartRequest {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return api.StartRequest{RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: key}
	}
	stale := approve(review, "stale")
	writeRESTPackageArchiveFixture(t, archive, "1.0.0", "Replaced archive")
	staleRun, err := caller.Start(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if result := waitRESTRun(t, ctx, caller, staleRun.ID); result.Status != "failed" ||
		!strings.Contains(result.Output, "package archive changed since review") {
		t.Fatalf("the approved operation did not reject changed bytes: %+v", result)
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatal("the stale approval removed the replacement:", err)
	}

	current, err := caller.PreparePackageRemoval(ctx, input)
	if err != nil || current.RevisionID == "" || current.RevisionID == review.RevisionID {
		t.Fatalf("the replacement did not get a new review revision: %+v, %v", current, err)
	}
	run, runErr := session.Start(ctx, approve(current, "current"))
	if runErr != nil {
		t.Fatal(runErr)
	}
	if result := waitRESTRun(t, ctx, caller, run.ID); result.Status != "succeeded" {
		t.Fatalf("the approved removal did not succeed: %+v", result)
	}
	job, err := caller.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.ID != run.ID || job.Status != "success" || job.Target.Fingerprint == "" {
		t.Fatalf("the removal did not use the shared broker monitor: %+v, %v", job, err)
	}
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatalf("the approved archive remains: %v", err)
	}
}

func writeRESTPackageArchiveFixture(t *testing.T, filename, version, title string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	compressed := gzip.NewWriter(file)
	archive := tar.NewWriter(compressed)
	manifest := "kind: workflow\nname: fixture\nversion: " + version + "\ntitle: " + title + "\n"
	if err := archive.WriteHeader(&tar.Header{Name: "workflows/fixture/package.yml", Mode: 0o600, Size: int64(len(manifest))}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write([]byte(manifest)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
}
