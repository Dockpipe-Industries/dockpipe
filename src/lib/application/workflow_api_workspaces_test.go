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

func TestRESTWorkspaceDiscoveryWithoutPairedBroker(t *testing.T) {
	const token = "workspace-discovery-fixture-caller-token"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "workspace-discovery-fixture-operator-token")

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
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", alias,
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

	session := api.NewClient(base, token, nil)
	capabilityWorkspace := callWorkflowCapability[api.LocalWorkspace](t, ctx, session,
		"dockpipe.workspace.current", struct{}{})
	if local != capabilityWorkspace {
		t.Fatalf("workspace discovery differs between typed and raw REST: %+v vs %+v", local, capabilityWorkspace)
	}
}
