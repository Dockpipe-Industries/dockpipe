//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPWorkspaceWorkflowTestDiscovery(t *testing.T) {
	const token = "fixture-workflow-test-list-token-000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-workflow-test-list-operator-000")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	workspace, outside := t.TempDir(), t.TempDir()
	write := func(root, path, data string) {
		t.Helper()
		target := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"first/alpha", "second/alpha", "second/beta", "second/ungranted"} {
		write(workspace, path+"/config.yml", "name: "+filepath.Base(path)+"\nsteps: []\n")
	}
	write(workspace, "first/alpha/tests/run.sh", "printf harmless")
	write(workspace, "first/alpha/tests/run.ps1", "Write-Output harmless")
	write(workspace, "second/alpha/tests/run.sh", "printf duplicate")
	write(workspace, "second/beta/tests/run.sh", "printf harmless")
	write(outside, "private/config.yml", "name: private\nsteps: []\n")
	write(outside, "private/tests/run.sh", "printf outside")
	if err := os.Symlink(filepath.Join(outside, "private/tests"), filepath.Join(workspace, "second/ungranted/tests")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "outside-link")); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{"compile": map[string]any{"workflows": []string{"first", "second", outside, "outside-link"}}})
	if err != nil {
		t.Fatal(err)
	}
	write(workspace, "dockpipe.config.json", string(config))
	write(workspace, "capabilities.json", `{"enable":["workflows.read"]}`)
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", filepath.Join(workspace, "capabilities.json"))
	caller := api.NewClient(base, token, nil)
	first := connectWorkflowMCP(t, ctx, base, token)
	defer first.Close()

	_, err = api.NewClient(base, "", nil).ListWorkspaceWorkflowTests(ctx, api.WorkspaceWorkflowTestsRequest{})
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)
	_, err = caller.ListWorkspaceWorkflowTests(ctx, api.WorkspaceWorkflowTestsRequest{Only: "../private"})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)

	selection := api.WorkspaceWorkflowTestsRequest{Limit: 1}
	page := callWorkflowMCP[struct{ Result api.WorkspaceWorkflowTests }](t, ctx, first, "dockpipe.workflow.workspace.tests", selection).Result
	want := []api.WorkspaceWorkflowTest{{Name: "alpha", Workflow: "first/alpha/config.yml", Script: "first/alpha/tests/run.sh"}}
	if !slices.Equal(page.Tests, want) || page.After != "alpha" {
		t.Fatalf("first test discovery page: %+v", page)
	}
	sdkPage, err := caller.ListWorkspaceWorkflowTests(ctx, selection)
	if err != nil || !slices.Equal(sdkPage.Tests, page.Tests) || sdkPage.After != page.After {
		t.Fatalf("REST and MCP did not match: %+v, %v", sdkPage, err)
	}

	cliTargets, err := discoverWorkflowTestTargets(workspace, "alpha")
	if err != nil || len(cliTargets) != 1 || cliTargets[0].ScriptAbs != filepath.Join(workspace, filepath.FromSlash(want[0].Script)) {
		t.Fatalf("MCP and CLI disagreed on the selected test entrypoint: %+v, %v", cliTargets, err)
	}
	second, err := caller.ListWorkspaceWorkflowTests(ctx, api.WorkspaceWorkflowTestsRequest{After: page.After, Limit: 1})
	if err != nil || len(second.Tests) != 1 || second.Tests[0].Name != "beta" || second.After != "" {
		t.Fatalf("second page exposed stale or outside entries: %+v, %v", second, err)
	}
	filtered, err := caller.ListWorkspaceWorkflowTests(ctx, api.WorkspaceWorkflowTestsRequest{Only: "beta"})
	if err != nil || !slices.Equal(filtered.Tests, second.Tests) {
		t.Fatalf("exact test filter: %+v, %v", filtered, err)
	}

	write(workspace, "workflows/default/config.yml", "name: default\nsteps: []\n")
	write(workspace, "workflows/default/tests/run.sh", "printf harmless")
	if err := os.Remove(filepath.Join(workspace, "dockpipe.config.json")); err != nil {
		t.Fatal(err)
	}
	fallback, err := caller.ListWorkspaceWorkflowTests(ctx, api.WorkspaceWorkflowTestsRequest{})
	if err != nil || len(fallback.Tests) != 1 || fallback.Tests[0].Workflow != "workflows/default/config.yml" {
		t.Fatalf("default workflow test root: %+v, %v", fallback, err)
	}
}
