//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPairedAppsLaunchOnExactWorker(t *testing.T) {
	const callerToken = "fixture-paired-app-caller-000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-paired-app-operator-0000000000")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	const payload = "paired app fixture launched"
	workspace := t.TempDir()
	workflow := filepath.Join(workspace, "report.yml")
	yaml := "name: report\nsteps:\n  - kind: host\n    cmd: echo '" + payload + "'\n"
	if err := os.WriteFile(workflow, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := contract.Profile{Workdir: workspace, WorkflowFile: workflow, TimeoutSeconds: 15}
	report := profile
	report.App = &contract.AppPresentation{Title: "Build report", Kind: contract.AppKindBackground}
	web := profile
	web.App = &contract.AppPresentation{Title: "Test dashboard", Kind: contract.AppKindWeb, URL: "https://app.example.invalid/report"}
	private := profile
	private.App = &contract.AppPresentation{Title: "Private report", Kind: contract.AppKindBackground}
	worker := contract.WorkerConfig{
		Profiles: map[string]contract.Profile{"report": report, "web": web, "private": private, "ordinary": profile},
	}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Profiles: []string{"report", "web", "ordinary"}}}
	scoped := startMCPPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), pairedCLIWorkerExecutable(t), worker, grants)
	config, err := json.Marshal(mcpCapabilityConfig{Enable: []string{"remote"}, ScopedState: scoped})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(capabilities, config, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	caller := api.NewClient(base, callerToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()

	var target contract.FeatureTarget
	for target.Node == "" {
		catalog, err := caller.RemoteTargetCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalog) == 1 && len(catalog[0].Apps) != 0 {
			target = catalog[0].Target
			break
		}
		waitForMCPFixture(t, ctx)
	}
	query := api.RemoteAppListRequest{Target: target, Limit: 1}
	page := callWorkflowMCP[struct{ Result api.RemoteAppPage }](t, ctx, first, "dockpipe.remote.app.list", query).Result
	if page.Target != target || page.NextOffset != 1 || len(page.Apps) != 1 || page.Apps[0].Profile != "report" ||
		page.Apps[0].AppPresentation != *report.App {
		t.Fatalf("MCP did not expose the first granted app and its presentation: %+v", page)
	}
	restPage, err := caller.RemoteApps(ctx, query)
	if err != nil || !reflect.DeepEqual(page, restPage) {
		t.Fatalf("the REST and MCP app pages differed: %+v, %v", restPage, err)
	}
	query.Offset = page.NextOffset
	next, err := caller.RemoteApps(ctx, query)
	if err != nil || next.Target != target || next.NextOffset != 0 || len(next.Apps) != 1 ||
		next.Apps[0].Profile != "web" || next.Apps[0].AppPresentation != *web.App {
		t.Fatalf("REST did not expose the second granted app: %+v, %v", next, err)
	}
	for _, denied := range []string{"private", "ordinary"} {
		request := api.RemoteAppStartRequest{Target: target, Profile: denied, JobID: "denied-" + denied}
		_, err := caller.StartRemoteApp(ctx, request)
		requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	}
	_, err = caller.ResolveRemoteAppBrowser(ctx, api.RemoteAppBrowserRequest{Target: target, Profile: "report"})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	_, err = caller.ResolveRemoteAppBrowser(ctx, api.RemoteAppBrowserRequest{Target: target, Profile: "web"})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)

	stale := target
	stale.Generation = remote.Hash("retired app worker")
	_, err = caller.StartRemoteApp(ctx, api.RemoteAppStartRequest{Target: stale, Profile: "report", JobID: "stale-app"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	request := api.RemoteAppStartRequest{Target: target, Profile: "report", JobID: "paired-app-fixture"}
	started := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, first, "dockpipe.remote.app.start", request).Result
	if started.ID != request.JobID || started.Target != target || started.Profile != request.Profile || started.RequestedBy == "" {
		t.Fatalf("MCP app launch did not use the captured broker job: %+v", started)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := api.NewClient(base, callerToken, nil)
	retried, err := second.StartRemoteApp(ctx, request)
	if err != nil || retried.Submission != started.Submission {
		t.Fatalf("retry admitted a different app job: %+v, %v", retried, err)
	}
	for {
		job, err := second.RemoteWorkflowStatus(ctx, api.RemoteJobReference{ID: request.JobID})
		if err != nil {
			t.Fatal(err)
		}
		if job.Resolved() {
			if job.Status != "success" || job.Submission != started.Submission ||
				job.Result == nil || !strings.Contains(job.Result.Log, payload) {
				t.Fatalf("reconnected client did not receive the app's signed job result: %+v", job)
			}
			break
		}
		waitForMCPFixture(t, ctx)
	}
}
