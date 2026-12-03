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
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/lib/domain/packagecontract"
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
	oldCatalog, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || oldCatalog.Command == nil {
		t.Fatalf("could not read the reviewed install command: %+v, %v", oldCatalog, err)
	}
	pinned := request
	pinned.CatalogSHA256 = oldCatalog.Command.Arguments[len(oldCatalog.Command.Arguments)-1]
	_, err = caller.PreparePackageInstall(ctx, pinned)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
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
			other.Hidden = true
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

func TestMCPPackageCatalogMatchesDesktopCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const token = "fixture-package-catalog-caller-0000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-package-catalog-operator-000000")
	remote := startMCPPackageCatalogFixture(t)
	workspace := t.TempDir()
	config, err := json.Marshal(mcpCapabilityConfig{
		Enable: []string{"packages.catalog"}, PackageSources: map[string]string{"fixture": remote.url},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "capabilities.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"))
	client := api.NewClient(base, token, nil)
	session := connectWorkflowMCP(t, ctx, base, token)
	defer session.Close()
	input := api.PackageCatalogRequest{Source: "fixture", Limit: 1}
	page, err := client.BrowsePackageCatalog(ctx, input)
	if err != nil || page.CatalogSHA256 == "" || !page.Done || len(page.Packages) != 1 || page.Packages[0].Kind != "workflow" {
		t.Fatalf("unexpected first catalog page: %+v, %v", page, err)
	}
	viaMCP := callWorkflowMCP[struct{ Result api.PackageCatalogPage }](t, ctx, session, "dockpipe.package.catalog", input).Result
	if !reflect.DeepEqual(page, viaMCP) {
		t.Fatalf("MCP returned a different catalog page: %+v", viaMCP)
	}
	_, err = client.PreparePackageInstall(ctx, api.PackageInstallRequest{Source: input.Source, Name: "fixture", Kind: "workflow"})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)

	remote.changed.Store(true)
	input.Offset, input.Snapshot = page.NextOffset, page.Snapshot
	_, err = client.BrowsePackageCatalog(ctx, input)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	input.Offset, input.Snapshot = 0, ""
	visible, err := client.BrowsePackageCatalog(ctx, input)
	if err != nil || len(visible.Packages) != 1 || visible.CatalogSHA256 == page.CatalogSHA256 {
		t.Fatalf("hidden package changed the browse view or escaped the full catalog digest: %+v, %v", visible, err)
	}

	input.IncludeHidden = true
	first, err := client.BrowsePackageCatalog(ctx, input)
	if err != nil || first.Done || len(first.Packages) != 1 {
		t.Fatalf("expected a second page when hidden packages are included: %+v, %v", first, err)
	}
	input.Offset, input.Snapshot = first.NextOffset, first.Snapshot
	last, err := client.BrowsePackageCatalog(ctx, input)
	if err != nil || !last.Done || len(last.Packages) != 1 || !last.Packages[0].Hidden {
		t.Fatalf("expected the hidden package on the final page: %+v, %v", last, err)
	}
	output, err := exec.CommandContext(ctx, executable, "package", "catalog", "--remote", remote.url, "--include-hidden").Output()
	if err != nil {
		t.Fatal(err)
	}
	var desktop packagecontract.RemoteCatalog
	if err := json.Unmarshal(output, &desktop); err != nil {
		t.Fatal(err)
	}
	actual := first.RemoteCatalog
	actual.Packages = append(actual.Packages, last.Packages...)
	if !reflect.DeepEqual(desktop, actual) || remote.downloads.Load() != 0 {
		t.Fatalf("paged catalog differs from the CLI or fetched an archive: %+v, want %+v", actual, desktop)
	}
}
