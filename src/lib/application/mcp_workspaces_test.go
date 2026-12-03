//go:build linux

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPWorkspaceDiscoveryWithoutPairedBroker(t *testing.T) {
	const token = "workspace-discovery-fixture-caller-token"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "workspace-discovery-fixture-operator-token")

	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	workspace := t.TempDir()
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["workspaces.read"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", alias,
		"--allow-submitted-workflows", "--capabilities-file", config)

	sdk := api.NewClient(base, token, nil)
	local, err := sdk.LocalWorkspace(ctx)
	if err != nil || local.Root != root {
		t.Fatalf("expected canonical workspace %q, got %+v, %v", root, local, err)
	}
	_, err = sdk.PairedWorkspaces(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
	_, err = api.NewClient(base, "", nil).LocalWorkspace(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)

	session := connectWorkflowMCP(t, ctx, base, token)
	defer session.Close()
	toolLocal := callWorkflowMCP[struct{ Result api.LocalWorkspace }](t, ctx, session,
		"dockpipe.workspace.current", struct{}{}).Result
	if local != toolLocal {
		t.Fatalf("workspace discovery differs between REST and MCP: %+v vs %+v", local, toolLocal)
	}
}
