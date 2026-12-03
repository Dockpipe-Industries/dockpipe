//go:build linux && (amd64 || arm64)

package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/terminalsession"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPairedRestrictedTerminalLifecycle(t *testing.T) {
	testMCPRestrictedTerminalLifecycle(t, true, false)
}

func TestMCPEmbeddedRestrictedTerminalLifecycle(t *testing.T) {
	t.Run("read-only", func(t *testing.T) {
		testMCPRestrictedTerminalLifecycle(t, false, false)
	})
	t.Run("writable", func(t *testing.T) {
		testMCPRestrictedTerminalLifecycle(t, false, true)
	})
}

func TestMCPEmbeddedRestrictedTerminalRejectsOverlappingAuthority(t *testing.T) {
	workspace, runtimeRoot, owner := t.TempDir(), t.TempDir(), t.TempDir()
	for _, tc := range []struct {
		name, file, runtimeRoot, state string
		host                           bool
	}{
		{name: "workspace owns grants", file: filepath.Join(workspace, "capabilities.json"), runtimeRoot: runtimeRoot},
		{name: "runtime owns grants", file: filepath.Join(runtimeRoot, "capabilities.json"), runtimeRoot: runtimeRoot},
		{name: "runtime is editable", file: filepath.Join(owner, "capabilities.json"), runtimeRoot: filepath.Join(workspace, "runtime")},
		{name: "state is mounted", file: filepath.Join(owner, "capabilities.json"), runtimeRoot: runtimeRoot, state: filepath.Join(runtimeRoot, "state")},
		{name: "same root has host authority", file: filepath.Join(owner, "capabilities.json"), runtimeRoot: runtimeRoot, host: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := mcpCapabilityConfig{
				Enable: []string{"terminal"}, LocalTerminalState: tc.state,
				LocalRestrictedTerminal: &mcpRestrictedTerminalConfig{RuntimeRoot: tc.runtimeRoot},
			}
			if tc.host {
				config.LocalTerminal = &remote.TerminalProfile{Executable: "/bin/sh"}
			}
			data, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(tc.file, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadMCPCapabilities(workspace, tc.file); err == nil {
				t.Fatal("accepted overlapping restricted terminal authority")
			}
		})
	}
}

func testMCPRestrictedTerminalLifecycle(t *testing.T, paired, writable bool) {
	t.Helper()
	const callerToken = "fixture-restricted-terminal-caller-0000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-restricted-terminal-operator-0000")

	ctx, stop := context.WithTimeout(t.Context(), 18*time.Second)
	defer stop()
	runtimeRoot, project := mcpRestrictedTerminalFixture(t, ctx)
	workspace := project
	rootID := "workspace"
	config := mcpCapabilityConfig{Enable: []string{"terminal"}}
	if paired {
		workspace = t.TempDir()
		rootID = "project"
		config.ScopedState = startMCPPairedRestrictedFixture(t, ctx, runtimeRoot, project)
	} else {
		config.LocalRestrictedTerminal = &mcpRestrictedTerminalConfig{RuntimeRoot: runtimeRoot, Writable: writable}
	}
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	configuration, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capabilities, configuration, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()
	var targets []api.TerminalTarget
	for len(targets) == 0 && ctx.Err() == nil {
		targets = callWorkflowMCP[struct{ Result []api.TerminalTarget }](t, ctx, first, "dockpipe.terminal.catalog", struct{}{}).Result
		if len(targets) == 0 {
			select {
			case <-ctx.Done():
			case <-time.After(70 * time.Millisecond):
			}
		}
	}
	if len(targets) != 1 || len(targets[0].Roots) != 1 {
		t.Fatalf("expected only the granted target and root: %+v", targets)
	}
	target := targets[0]
	if root := target.Roots[0]; root.ID != rootID || !root.Restricted || root.Write != writable {
		t.Fatalf("unexpected restricted terminal grant: %+v", root)
	}

	caller := api.NewClient(base, callerToken, nil)
	input := api.TerminalOpenInput{Target: target.Target, Epoch: target.Epoch, Root: rootID, Columns: 80, Rows: 24}
	_, err = caller.PrepareTerminal(ctx, input)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	input.Restricted = true
	input.Root = "private"
	_, err = caller.PrepareTerminal(ctx, input)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	input.Root = rootID
	intent, err := caller.PrepareTerminal(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	opened := callMCPTerminal(t, ctx, first, "open", intent)
	ref := intent.Reference()
	if opened.Reference != ref {
		t.Fatalf("open returned the wrong reference: %+v", opened)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()
	awaitMCPTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "running" })

	command := `test -t 0 && test "$PWD" = /workspace && test -r visible && test ! -e outside && `
	if writable {
		command += "printf approved > scratch && "
	} else {
		command += "! (printf denied > scratch) && "
	}
	command += `printf '__%s__\n' RESTRICTED_MCP_PTY`
	callMCPTerminal(t, ctx, second, "input", contract.TerminalInput{Reference: ref, Sequence: 1, Data: []byte(command + "\n")})
	awaitMCPTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool {
		return view.AckSequence == 1 && bytes.Contains(view.Data, []byte("__RESTRICTED_MCP_PTY__\r\n"))
	})
	data, err := os.ReadFile(filepath.Join(project, "scratch"))
	if writable {
		if err != nil || string(data) != "approved" {
			t.Fatalf("approved workspace write: %q, %v", data, err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatalf("read-only project mount changed: %v", err)
	}
	callMCPTerminal(t, ctx, second, "close", ref)
	awaitMCPTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "closed" })
	released, err := caller.ReleaseTerminal(ctx, ref)
	if err != nil || released.Reference != ref || released.State != "closed" {
		t.Fatalf("release returned an unexpected result: %+v, %v", released, err)
	}
}

func startMCPPairedRestrictedFixture(t *testing.T, ctx context.Context, runtimeRoot, project string) string {
	t.Helper()
	workerRoot := filepath.Join(t.TempDir(), "worker")
	permissions := remote.FeaturePermissions{
		Schema:                    contract.FeatureVersion,
		RestrictedTerminalRuntime: runtimeRoot,
		Roots: []remote.FeatureRootPermission{
			{FeatureRoot: contract.FeatureRoot{ID: "project", Name: "Project", RestrictedTerminal: true}, Path: project},
			{FeatureRoot: contract.FeatureRoot{ID: "private", Name: "Private", RestrictedTerminal: true}, Path: t.TempDir()},
		},
	}
	if err := remote.SaveFeaturePermissions(workerRoot, permissions); err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{{Feature: "terminal.restricted", Scope: "limit", Roots: []string{"project"}}}
	return startMCPPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
}

func mcpRestrictedTerminalFixture(t *testing.T, ctx context.Context) (string, string) {
	t.Helper()
	required := os.Getenv("DOCKPIPE_REQUIRE_TERMINAL_ISOLATION") == "1"
	busybox, err := os.ReadFile("/usr/bin/busybox")
	if os.IsNotExist(err) && !required {
		t.Skip("requires a statically linked BusyBox shell")
	}
	if err != nil {
		t.Fatal(err)
	}
	runtimeRoot, project := t.TempDir(), t.TempDir()
	for _, name := range []string{"bin", "dev", "proc", "tmp", "run", "home", "workspace"} {
		if err := os.Mkdir(filepath.Join(runtimeRoot, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "bin", "sh"), busybox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "visible"), []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "host-only")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(project, "outside")); err != nil {
		t.Fatal(err)
	}
	_, err = terminalsession.RestrictedProvider(ctx, terminalsession.RestrictedProfile{RuntimeRoot: runtimeRoot, Workspace: project})
	if errors.Is(err, terminalsession.ErrRestrictedUnavailable) && !required {
		t.Skipf("restricted terminal provider unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return runtimeRoot, project
}
