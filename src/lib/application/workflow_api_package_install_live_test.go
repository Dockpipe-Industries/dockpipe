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
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/packagebuild"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTPackageInstallWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-package-install-caller-0000000"
	const operatorToken = "fixture-package-install-operator-000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())

	remote := startPackageCatalogFixture(t)
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "dockpipe.config.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(workflowCapabilityConfig{
		Enable: []string{"packages.install", "packages.catalog", "packages.read"}, PackageSources: map[string]string{"fixture": remote.url},
	})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(capabilities, config, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	base, _ := runRESTFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"), capabilities)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := api.NewClient(base, callerToken, nil)

	sources, err := caller.PackageSources(ctx)
	if err != nil || !slices.Equal(sources, []string{"fixture"}) {
		t.Fatalf("unexpected configured package sources: %v, %v", sources, err)
	}
	_, err = caller.PreparePackageInstall(ctx, api.PackageInstallRequest{Source: "unconfigured", Kind: "workflow", Name: "fixture"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	request := api.PackageInstallRequest{Source: "fixture", Kind: "workflow", Name: "fixture"}
	review := callWorkflowCapability[api.Validation](t, ctx, session, "dockpipe.package.prepare_install", request)
	if review.RevisionID == "" {
		t.Fatalf("REST did not prepare installation: %+v", review)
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
	if result := waitRESTRun(t, ctx, caller, started.ID); result.Status != "failed" ||
		!strings.Contains(result.Output, "package catalog changed since review") || remote.downloads.Load() != 0 {
		t.Fatalf("changed catalog reached installation: %+v", result)
	}
	current, err := caller.PreparePackageInstall(ctx, request)
	if err != nil || current.RevisionID == "" || current.RevisionID == review.RevisionID {
		t.Fatalf("changed catalog did not require a new review: %+v, %v", current, err)
	}

	run, runErr := session.Start(ctx, approve(current, "updated-catalog"))
	if runErr != nil {
		t.Fatal(runErr)
	}
	if result := waitRESTRun(t, ctx, caller, run.ID); result.Status != "succeeded" {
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

	catalogInput := api.PackageCatalogRequest{Source: "fixture"}
	firstPage, err := caller.BrowsePackageCatalog(ctx, catalogInput)
	if err != nil || len(firstPage.Packages) != 1 || firstPage.Packages[0].Version != "1.0.0" {
		t.Fatalf("missing original marketplace selection: %+v, %v", firstPage, err)
	}
	picked := request
	picked.Version = firstPage.Packages[0].Version
	picked.ArchiveSHA256 = firstPage.Packages[0].SHA256

	remote.updated.Store(true)
	// Reject the stale Marketplace row even when the caller did not pin the full catalog.
	_, err = caller.PreparePackageInstall(ctx, picked)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	newPage := callWorkflowCapability[api.PackageCatalogPage](t, ctx, session, "dockpipe.package.catalog", catalogInput)
	if len(newPage.Packages) != 1 || newPage.Packages[0].Version != "2.0.0" {
		t.Fatalf("missing replacement marketplace selection: %+v", newPage)
	}
	picked.Version = newPage.Packages[0].Version
	_, err = caller.PreparePackageInstall(ctx, picked)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)

	picked.ArchiveSHA256 = "invalid"
	_, err = caller.PreparePackageInstall(ctx, picked)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	picked.ArchiveSHA256 = newPage.Packages[0].SHA256
	picked.CatalogSHA256 = newPage.CatalogSHA256
	next := callWorkflowCapability[api.Validation](t, ctx, session, "dockpipe.package.prepare_install", picked)
	restNext, err := caller.PreparePackageInstall(ctx, picked)
	if err != nil || next.RevisionID == "" || restNext.RevisionID != next.RevisionID || next.RevisionID == current.RevisionID || remote.downloads.Load() != 1 {
		t.Fatalf("new Marketplace version did not receive a distinct approval revision: %+v, %+v, %v", next, restNext, err)
	}
	_, err = caller.Start(ctx, api.StartRequest{RevisionID: next.RevisionID, Target: "local", IdempotencyKey: "unapproved-update"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	updateRequest := approve(next, "approved-update")
	update, updateErr := session.Start(ctx, updateRequest)
	if updateErr != nil {
		t.Fatal(updateErr)
	}
	reconnected := api.NewClient(base, callerToken, nil)
	if result := waitRESTRun(t, ctx, caller, update.ID); result.Status != "succeeded" {
		t.Fatalf("approved newer version failed: %+v", result)
	}
	monitored := callWorkflowCapability[contract.Job](t, ctx, reconnected,
		"dockpipe.run.monitor", api.MonitorRunRequest{RunID: update.ID, Summary: true})
	if monitored.ID != update.ID || monitored.Status != "success" {
		t.Fatalf("reconnecting caller could not read the monitored update: %+v", monitored)
	}
	inventory, err := caller.ListInstalledPackages(ctx, api.PackageInventoryRequest{})
	if err != nil {
		t.Fatal(err)
	}
	versions := make([]string, 0, 2)
	for _, entry := range inventory.Packages {
		if entry.Kind == "workflow" && entry.Name == "fixture" {
			versions = append(versions, entry.Version)
		}
	}
	slices.Sort(versions)
	if !slices.Equal(versions, []string{"1.0.0", "2.0.0"}) || remote.downloads.Load() != 2 {
		t.Fatalf("new version did not publish once alongside the installed version: %v, downloads=%d", versions, remote.downloads.Load())
	}
}

type mcpPackageCatalogFixture struct {
	url       string
	changed   atomic.Bool
	updated   atomic.Bool
	downloads atomic.Int32
}

func startPackageCatalogFixture(t *testing.T) *mcpPackageCatalogFixture {
	t.Helper()
	fixture := &mcpPackageCatalogFixture{}
	mux := http.NewServeMux()
	prepare := func(version string) packagebuild.StoreArtifact {
		t.Helper()
		name := "dockpipe-workflow-fixture-" + version + ".tar.gz"
		archive := filepath.Join(t.TempDir(), name)
		writeRESTPackageArchiveFixture(t, archive, version, "Fixture archive")
		data, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, _ *http.Request) {
			fixture.downloads.Add(1)
			_, _ = w.Write(data)
		})
		return packagebuild.StoreArtifact{
			Name: "fixture", Version: version, Tarball: name, SHA256: hex.EncodeToString(digest[:]), SizeBytes: int64(len(data)),
		}
	}
	original, replacement := prepare("1.0.0"), prepare("2.0.0")
	mux.HandleFunc("/catalog.json", func(w http.ResponseWriter, _ *http.Request) {
		manifest := packagebuild.StoreBuildManifest{Schema: 1}
		selection := original
		if fixture.updated.Load() {
			selection = replacement
		}
		manifest.Packages.Workflows = []packagebuild.StoreArtifact{selection}
		if fixture.changed.Load() {
			other := original
			other.Name = "other"
			other.Hidden = true
			other.Tarball = "dockpipe-workflow-other-1.0.0.tar.gz"
			manifest.Packages.Workflows = append(manifest.Packages.Workflows, other)
		}
		_ = json.NewEncoder(w).Encode(manifest)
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

func TestRESTPackageCatalogMatchesDesktopCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const token = "fixture-package-catalog-caller-0000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-package-catalog-operator-000000")
	remote := startPackageCatalogFixture(t)
	workspace := t.TempDir()
	config, err := json.Marshal(workflowCapabilityConfig{
		Enable: []string{"packages.catalog"}, PackageSources: map[string]string{"fixture": remote.url},
	})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(capabilities, config, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	base, _ := runRESTFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"), capabilities)
	client := api.NewClient(base, token, nil)
	session := api.NewClient(base, token, nil)
	input := api.PackageCatalogRequest{Source: "fixture", Limit: 1}
	page, err := client.BrowsePackageCatalog(ctx, input)
	if err != nil || page.CatalogSHA256 == "" || !page.Done || len(page.Packages) != 1 || page.Packages[0].Kind != "workflow" {
		t.Fatalf("unexpected first catalog page: %+v, %v", page, err)
	}
	fromCapability := callWorkflowCapability[api.PackageCatalogPage](t, ctx, session, "dockpipe.package.catalog", input)
	if !reflect.DeepEqual(page, fromCapability) {
		t.Fatalf("REST returned a different catalog page: %+v", fromCapability)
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
