//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPScopeMatchesCLIAndSDK(t *testing.T) {
	const token = "workflow-scope-fixture-caller-token"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "workflow-scope-fixture-operator-token")

	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	workspace := t.TempDir()
	t.Setenv("DOCKPIPE_BIN", "/fixture/dockpipe")
	t.Setenv("DOCKPIPE_WORKFLOW_NAME", "scope.fixture")
	for _, key := range []string{"DOCKPIPE_SOURCE_ROOT", "DOCKPIPE_ARTIFACT_ROOT", "DOCKPIPE_OUTPUT_ROOT",
		infrastructure.EnvDockpipeEventLog, infrastructure.EnvDockpipeEventIndex} {
		t.Setenv(key, "")
	}
	config := filepath.Join(t.TempDir(), "scope.json")
	if err := os.WriteFile(config, []byte(`{"enable":["scope.read"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace,
		"--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, token, nil)
	session := connectWorkflowMCP(t, ctx, base, token)
	defer session.Close()

	scopeJSON, err := captureStdout(t, func() error { return cmdScope([]string{"--workdir", workspace}) })
	if err != nil {
		t.Fatal(err)
	}
	var cli api.Scope
	if err := json.Unmarshal([]byte(scopeJSON), &cli); err != nil {
		t.Fatal(err)
	}
	scope, err := sdk.CurrentScope(ctx)
	if err != nil || scope != cli || scope.Workdir != workspace {
		t.Fatalf("REST scope does not match CLI scope: %+v vs %+v, %v", scope, cli, err)
	}
	mcpScope := callWorkflowMCP[struct{ Result api.Scope }](t, ctx, session, "dockpipe.scope.current", struct{}{}).Result
	if mcpScope != cli {
		t.Fatalf("MCP scope does not match CLI scope: %+v vs %+v", mcpScope, cli)
	}

	cases := []struct {
		request api.ScopePathRequest
		args    []string
	}{
		{api.ScopePathRequest{Scope: "source", Path: "src/lib"}, []string{"source", "src", "lib"}},
		{api.ScopePathRequest{Scope: "output"}, []string{"output"}},
		{api.ScopePathRequest{Scope: "custom.fixture", Path: "note.txt"}, []string{"custom.fixture", "note.txt"}},
		{api.ScopePathRequest{Workflow: "other.fixture", Path: "log.txt"}, []string{"workflow", "other.fixture", "log.txt"}},
	}
	for _, item := range cases {
		cliPath, err := captureStdout(t, func() error {
			return cmdScope(append([]string{"--workdir", workspace}, item.args...))
		})
		if err != nil {
			t.Fatal(err)
		}
		restPath, err := sdk.ResolveScopePath(ctx, item.request)
		if err != nil || restPath.Path != cliPath {
			t.Fatalf("REST path for %+v does not match CLI: %q vs %q, %v", item.request, restPath.Path, cliPath, err)
		}
		mcpPath := callWorkflowMCP[struct{ Result api.ScopePath }](t, ctx, session,
			"dockpipe.scope.path", item.request).Result
		if mcpPath != restPath {
			t.Fatalf("MCP path does not match REST: %+v vs %+v", mcpPath, restPath)
		}
	}
	if _, err := os.Stat(scope.ArtifactRoot); !os.IsNotExist(err) {
		t.Fatalf("scope inspection created an artifact directory: %v", err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(workspace, "outside")); err != nil {
		t.Fatal(err)
	}

	for _, request := range []api.ScopePathRequest{
		{Scope: "source", Workflow: "other.fixture"},
		{Scope: "source", Path: "../secret"},
		{Scope: "source", Path: "/secret"},
		{Scope: "source", Path: "outside/file"},
		{Scope: "resolver", Path: "codex/auth-dir"},
		{Scope: ".."},
		{Workflow: ".."},
		{Workflow: "other.fixture."},
	} {
		_, err := sdk.ResolveScopePath(ctx, request)
		requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	}
}
