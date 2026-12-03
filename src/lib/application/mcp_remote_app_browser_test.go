//go:build linux && (amd64 || arm64)

package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain/browser"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPairedWebAppPresentation(t *testing.T) {
	chromium := os.Getenv("DOCKPIPE_TEST_CHROMIUM")
	if chromium == "" {
		t.Skip("set DOCKPIPE_TEST_CHROMIUM to an installed Chromium executable")
	}
	const callerToken = "fixture-web-app-caller-000000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-web-app-operator-000000000000")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()

	workspace := t.TempDir()
	origin := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/app" {
			http.NotFound(response, request)
			return
		}
		content, err := os.ReadFile(filepath.Join(workspace, "app.ready"))
		if err != nil || string(content) != "ready" {
			http.Error(response, "App is waiting for launch", http.StatusServiceUnavailable)
			return
		}
		response.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = response.Write([]byte(`<button onclick="this.textContent = 'Paired app opened'">Open report</button>`))
	}))
	t.Cleanup(origin.Close)

	task := []byte(`name: report
steps:
  - kind: host
    cmd: |
      printf ready > "$DOCKPIPE_WORKDIR/app.ready"
`)
	workflow := filepath.Join(workspace, "report.yml")
	if err := os.WriteFile(workflow, task, 0o600); err != nil {
		t.Fatal(err)
	}

	app := contract.AppPresentation{Title: "Paired report", Kind: contract.AppKindWeb, URL: origin.URL + "/app"}
	config := contract.WorkerConfig{Profiles: map[string]contract.Profile{
		"report": {Workdir: workspace, WorkflowFile: workflow, App: &app, TimeoutSeconds: 15},
	}}
	renderer := startMCPBrowserRendererFixture(t, ctx, chromium)
	originAddress := strings.TrimPrefix(origin.URL, "http://")
	permission := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true,
		BrowserRenderer: renderer, LoopbackDestination: originAddress}
	grants := []contract.AccessGrant{
		{Feature: "workflows.run", Profiles: []string{"report"}},
		{Feature: "browser.connect", Scope: "limit", Addresses: []string{renderer, originAddress}},
	}
	workerRoot := filepath.Join(t.TempDir(), "workflow-worker")
	executable := pairedCLIWorkerExecutable(t)
	scoped := startMCPPairedFixture(t, ctx, config, grants, func(ctx context.Context, worker contract.WorkerConfig) error {
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		done := make(chan error, 2)
		go func() { done <- remote.RunWorkflowWorker(ctx, workerRoot, executable, worker) }()
		go func() { done <- runMCPBrowserRelayFixture(ctx, worker, permission) }()
		first := <-done
		stop()
		second := <-done
		if first != nil && !errors.Is(first, context.Canceled) {
			return first
		}
		return second
	})

	capabilities, err := json.Marshal(mcpCapabilityConfig{Enable: []string{"remote", "browser"}, ScopedState: scoped})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(path, capabilities, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", path)
	sdk := api.NewClient(base, callerToken, nil)
	var workflowTarget, browserTarget contract.FeatureTarget
	for workflowTarget.Node == "" || browserTarget.Node == "" {
		workers, err := sdk.RemoteTargetCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(workers) == 1 && len(workers[0].Apps) == 1 {
			workflowTarget = workers[0].Target
		}
		browsers, err := sdk.BrowserCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(browsers) == 1 {
			browserTarget = browsers[0].Target
		}
		if workflowTarget.Node == "" || browserTarget.Node == "" {
			waitForMCPFixture(t, ctx)
		}
	}
	if workflowTarget.Node != browserTarget.Node || workflowTarget.Fingerprint != browserTarget.Fingerprint ||
		workflowTarget.Generation == browserTarget.Generation {
		t.Fatalf("fixture did not provide separate app and browser generations: %+v / %+v", workflowTarget, browserTarget)
	}

	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()
	launch := api.RemoteAppStartRequest{Target: workflowTarget, Profile: "report", JobID: "paired-web-report"}
	started := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, first, "dockpipe.remote.app.start", launch).Result
	if started.ID != launch.JobID || started.Target != workflowTarget {
		t.Fatalf("app launched on the wrong target: %+v", started)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	ref := api.RemoteJobReference{ID: started.ID}
	for {
		job, err := sdk.RemoteWorkflowStatus(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if job.Resolved() {
			if job.Status != "success" || job.Target != workflowTarget {
				t.Fatalf("paired web app did not start successfully: %+v", job)
			}
			break
		}
		waitForMCPFixture(t, ctx)
	}

	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()
	request := api.RemoteAppBrowserRequest{Target: workflowTarget, Profile: "report"}
	mcpPresentation := callWorkflowMCP[struct{ Result api.RemoteAppBrowser }](t, ctx, second, "dockpipe.remote.app.browser", request).Result
	presentation, err := sdk.ResolveRemoteAppBrowser(ctx, request)
	if err != nil || presentation != mcpPresentation || presentation.Target != browserTarget || presentation.Address != app.URL {
		t.Fatalf("presentation did not resolve the exact app address and browser generation: %+v, %v", presentation, err)
	}
	obsolete := request
	obsolete.Target = browserTarget
	_, err = sdk.ResolveRemoteAppBrowser(ctx, obsolete)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	session, err := sdk.OpenBrowser(ctx, presentation.Target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sdk.NavigateBrowser(ctx, session, presentation.Address); err != nil {
		t.Fatal(err)
	}
	snapshot, element := waitMCPBrowserElement(t, ctx, second, session.ID, "button", "Open report")
	click := browser.Command{Kind: "element-click", SnapshotID: snapshot, ElementRef: element}
	if result := callMCPBrowserAction(t, ctx, second, session.ID, click); !result.Ready {
		t.Fatalf("the app's scoped browser control could not be activated: %s", result.Message)
	}
	waitMCPBrowserElement(t, ctx, second, session.ID, "button", "Paired app opened")
	if _, err := sdk.CloseBrowser(ctx, session); err != nil {
		t.Fatal(err)
	}
}
