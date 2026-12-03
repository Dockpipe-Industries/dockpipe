//go:build linux

package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure/packagebuild"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPackageInstallWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-package-install-caller-0000000"
	const operatorToken = "fixture-package-install-operator-000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())

	remote := startMCPPackageCatalogFixture(t)
	workspace := t.TempDir()
	config, err := json.Marshal(mcpCapabilityConfig{
		Enable: []string{"packages.install"}, PackageSources: map[string]string{"fixture": remote.url},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "capabilities.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
	defer cancel()
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"))
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := connectWorkflowMCP(t, ctx, base, callerToken)
	defer session.Close()

	sources, err := caller.PackageSources(ctx)
	if err != nil || !slices.Equal(sources, []string{"fixture"}) {
		t.Fatalf("unexpected configured package sources: %v, %v", sources, err)
	}
	_, err = caller.PreparePackageInstall(ctx, api.PackageInstallRequest{Source: "unconfigured", Kind: "workflow", Name: "fixture"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	request := api.PackageInstallRequest{Source: "fixture", Kind: "workflow", Name: "fixture"}
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, session, "dockpipe.package.prepare_install", request).Result
	if review.RevisionID == "" {
		t.Fatalf("MCP did not prepare installation: %+v", review)
	}
	retry, err := caller.PreparePackageInstall(ctx, request)
	if err != nil || retry.RevisionID != review.RevisionID || remote.downloads.Load() != 0 {
		t.Fatalf("preparing the same catalog installed anything or changed its revision: %+v, %v", retry, err)
	}

	approve := func(review api.Validation, key string) api.StartRequest {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return api.StartRequest{RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: key}
	}
	stale := approve(review, "stale-catalog")
	remote.changed.Store(true)
	started, err := caller.Start(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if result := waitMCPRun(t, ctx, caller, started.ID); result.Status != "failed" ||
		!strings.Contains(result.Output, "package catalog changed since review") || remote.downloads.Load() != 0 {
		t.Fatalf("changed catalog reached installation: %+v", result)
	}
	current, err := caller.PreparePackageInstall(ctx, request)
	if err != nil || current.RevisionID == "" || current.RevisionID == review.RevisionID {
		t.Fatalf("changed catalog did not require a new review: %+v, %v", current, err)
	}

	run := callWorkflowMCP[api.Run](t, ctx, session, "dockpipe.workflow.run", approve(current, "updated-catalog"))
	if result := waitMCPRun(t, ctx, caller, run.ID); result.Status != "succeeded" {
		t.Fatalf("approved installation failed: %+v", result)
	}
	job, err := caller.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.ID != run.ID || job.Status != "success" || job.Target.Node == "" {
		t.Fatalf("installation did not use the shared monitor: %+v, %v", job, err)
	}
	installed := filepath.Join(global, "packages", "workflows", "dockpipe-workflow-fixture-1.0.0.tar.gz")
	if _, err := os.Stat(installed); err != nil || remote.downloads.Load() != 1 {
		t.Fatalf("installation did not publish the selected archive exactly once: %v", err)
	}
}

type mcpPackageCatalogFixture struct {
	url       string
	changed   atomic.Bool
	downloads atomic.Int32
}

func startMCPPackageCatalogFixture(t *testing.T) *mcpPackageCatalogFixture {
	t.Helper()
	const name = "dockpipe-workflow-fixture-1.0.0.tar.gz"
	archive := filepath.Join(t.TempDir(), name)
	writeMCPPackageRemovalFixture(t, archive, "Fixture archive")
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	selection := packagebuild.StoreArtifact{
		Name: "fixture", Version: "1.0.0", Tarball: name, SHA256: hex.EncodeToString(digest[:]), SizeBytes: int64(len(data)),
	}
	fixture := &mcpPackageCatalogFixture{}
	mux := http.NewServeMux()
	mux.HandleFunc("/catalog.json", func(w http.ResponseWriter, _ *http.Request) {
		manifest := packagebuild.StoreBuildManifest{Schema: 1}
		manifest.Packages.Workflows = []packagebuild.StoreArtifact{selection}
		if fixture.changed.Load() {
			other := selection
			other.Name = "other"
			other.Tarball = "dockpipe-workflow-other-1.0.0.tar.gz"
			manifest.Packages.Workflows = append(manifest.Packages.Workflows, other)
		}
		_ = json.NewEncoder(w).Encode(manifest)
	})
	mux.HandleFunc("/"+name, func(w http.ResponseWriter, _ *http.Request) {
		fixture.downloads.Add(1)
		_, _ = w.Write(data)
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	fixture.url = server.URL + "/catalog.json"
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	trust := filepath.Join(t.TempDir(), "fixture.pem")
	if err := os.WriteFile(trust, cert, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", trust)
	return fixture
}
