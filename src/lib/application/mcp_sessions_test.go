//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/sessioncmd"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPSessionInventoryMatchesRuntime(t *testing.T) {
	const token = "fixture-session-caller-000000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-session-operator-000000000000")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	root := t.TempDir()
	for _, arguments := range [][]string{
		{"init", "--initial-branch=main"},
		{"-c", "user.name=Session fixture", "-c", "user.email=fixture@example.invalid",
			"-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "Initialize session fixture"},
	} {
		command := exec.CommandContext(ctx, "git", append([]string{"-C", root}, arguments...)...)
		command.Env = mcpGitEnvironment()
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("initialize fixture: %v\n%s", err, output)
		}
	}

	var created []*infrastructure.GitSession
	for _, id := range []string{"session-a", "session-b"} {
		session, err := infrastructure.CreateSessionBranch(infrastructure.GitSessionRequest{
			SourceDir: root, SessionID: id, Mode: "managed", Checkpoint: "manual",
		})
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, session)
	}

	text, err := captureStdout(t, func() error {
		return sessioncmd.Run([]string{"inspect", "session-a", "--json", "--workdir", root})
	})
	var cli infrastructure.GitSession
	if err != nil || json.Unmarshal([]byte(text), &cli) != nil || cli.SessionID != "session-a" {
		t.Fatalf("CLI did not read the fixture session: %v", err)
	}

	outside := t.TempDir()
	forged := cli
	forged.SessionID = "forged-session"
	data, err := json.Marshal(forged)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "session.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(created[0].Storage.Metadata), forged.SessionID)); err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["sessions.read"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", root, "--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, token, nil)
	mcp := connectWorkflowMCP(t, ctx, base, token)
	defer mcp.Close()

	first := callWorkflowMCP[struct{ Result api.SessionList }](t, ctx, mcp, "dockpipe.session.list", api.SessionListRequest{Limit: 1}).Result
	if len(first.Sessions) != 1 || first.Sessions[0].ID != cli.SessionID || first.NextAfter != cli.SessionID {
		t.Fatalf("MCP returned the wrong first page: %+v", first)
	}
	second, err := sdk.Sessions(ctx, api.SessionListRequest{Limit: 1, After: first.NextAfter})
	if err != nil || len(second.Sessions) != 1 || second.Sessions[0].ID != "session-b" || second.NextAfter != "" {
		t.Fatalf("REST returned the wrong next page: %+v, %v", second, err)
	}
	inspected, err := sdk.InspectSession(ctx, api.SessionReference{ID: cli.SessionID})
	if err != nil || inspected != first.Sessions[0] || inspected.Branch != cli.Repo.SessionRef ||
		inspected.Checkpoint != cli.Policy.Checkpoint || filepath.IsAbs(inspected.Workspace) {
		t.Fatalf("REST did not match MCP and the runtime CLI: %+v, %v", inspected, err)
	}

	_, err = sdk.InspectSession(ctx, api.SessionReference{ID: "../session-a"})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	_, err = sdk.InspectSession(ctx, api.SessionReference{ID: forged.SessionID})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
	unauthorized := api.NewClient(base, "", nil)
	_, err = unauthorized.Sessions(ctx, api.SessionListRequest{})
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)

	other, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", created[0].Storage.Workspace,
		"--allow-submitted-workflows", "--capabilities-file", config)
	subset := api.NewClient(other, token, nil)
	current, err := subset.Sessions(ctx, api.SessionListRequest{})
	if err != nil || len(current.Sessions) != 1 || current.Sessions[0].ID != cli.SessionID || current.Sessions[0].Workspace != "." {
		t.Fatalf("managed workspace did not resolve only its current session: %+v, %v", current, err)
	}
	_, err = subset.InspectSession(ctx, api.SessionReference{ID: "session-b"})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
}
