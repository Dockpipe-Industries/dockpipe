//go:build linux

package application

import (
	"archive/tar"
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

func TestMCPPackageRemovalWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-package-remove-caller-000000000"
	const operatorToken = "fixture-package-remove-operator-000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())

	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "capabilities.json"), []byte(`{"enable":["packages.remove"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(global, "packages", "workflows", "dockpipe-workflow-fixture-1.0.0.tar.gz")
	writeMCPPackageArchiveFixture(t, archive, "1.0.0", "Original archive")

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"))
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := connectWorkflowMCP(t, ctx, base, callerToken)
	defer session.Close()

	input := api.PackageRemovalRequest{Path: archive}
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, session, "dockpipe.package.prepare_remove", input).Result
	reviewAgain, err := caller.PreparePackageRemoval(ctx, input)
	if err != nil || review.RevisionID == "" || reviewAgain.RevisionID != review.RevisionID {
		t.Fatalf("MCP and SDK did not prepare the same archive: %+v, %+v, %v", review, reviewAgain, err)
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatal("preparing a review changed the package archive:", err)
	}
	_, err = caller.Start(ctx, api.StartRequest{RevisionID: review.RevisionID, Target: "local", IdempotencyKey: "unapproved"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	approve := func(review api.Validation, key string) api.StartRequest {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return api.StartRequest{RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: key}
	}
	stale := approve(review, "stale")
	writeMCPPackageArchiveFixture(t, archive, "1.0.0", "Replaced archive")
	staleRun, err := caller.Start(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if result := waitMCPRun(t, ctx, caller, staleRun.ID); result.Status != "failed" ||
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
	run := callWorkflowMCP[api.Run](t, ctx, session, "dockpipe.workflow.run", approve(current, "current"))
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if result := waitMCPRun(t, ctx, caller, run.ID); result.Status != "succeeded" {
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

func writeMCPPackageArchiveFixture(t *testing.T, filename, version, title string) {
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
