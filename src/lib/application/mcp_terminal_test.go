//go:build linux

package application

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPPairedTerminalLifecycle(t *testing.T) {
	const callerToken = "fixture-terminal-caller-0000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-terminal-operator-000000000000")
	ctx, stop := context.WithTimeout(t.Context(), 18*time.Second)
	defer stop()
	state := startMCPPairedTerminalFixture(t, ctx)
	workspace := t.TempDir()
	capabilities := filepath.Join(workspace, "capabilities.json")
	config := `{"enable":["terminal"],"scoped_remote_state":"` + state + `"}`
	if err := os.WriteFile(capabilities, []byte(config), 0o600); err != nil {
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
	if len(targets) != 1 || len(targets[0].Roots) != 1 || targets[0].Roots[0].ID != "project" {
		t.Fatalf("wrong scoped terminal catalog: %+v", targets)
	}
	captured := targets[0]
	caller := api.NewClient(base, callerToken, nil)
	sdkTargets, err := caller.TerminalCatalog(ctx)
	if err != nil || len(sdkTargets) != 1 || sdkTargets[0].Target != captured.Target || sdkTargets[0].Epoch != captured.Epoch {
		t.Fatalf("REST SDK did not return the MCP target: %+v, %v", sdkTargets, err)
	}
	_, err = caller.PrepareTerminal(ctx, api.TerminalOpenInput{Target: captured.Target, Epoch: captured.Epoch, Root: "private", Columns: 80, Rows: 24})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	intent := callWorkflowMCP[struct{ Result contract.TerminalOpen }](t, ctx, first, "dockpipe.terminal.prepare", api.TerminalOpenInput{
		Target: captured.Target, Epoch: captured.Epoch, Root: "project", Columns: 80, Rows: 24,
	}).Result
	if err := intent.Validate(); err != nil {
		t.Fatal(err)
	}
	opened := callMCPPairedTerminal(t, ctx, first, "open", intent)
	if opened.Reference != intent.Reference() || opened.State != "queued" && opened.State != "opening" && opened.State != "running" {
		t.Fatalf("unexpected open result: %+v", opened)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()
	ref := opened.Reference
	awaitMCPPairedTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "running" })
	if _, err := caller.ResizeTerminal(ctx, contract.TerminalResize{Reference: ref, Columns: 111, Rows: 37}); err != nil {
		t.Fatal(err)
	}
	callMCPPairedTerminal(t, ctx, second, "input", contract.TerminalInput{
		Reference: ref, Sequence: 1, Data: []byte("stty size; printf '__%s__\\n' MCP_PAIRED_PTY\n"),
	})
	view := awaitMCPPairedTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool {
		return view.AckSequence == 1 && bytes.Contains(view.Data, []byte("__MCP_PAIRED_PTY__\r\n"))
	})
	if !bytes.Contains(view.Data, []byte("37 111\r\n")) {
		t.Fatalf("worker did not apply the requested resize: %q", view.Data)
	}
	newOutput := callMCPPairedTerminal(t, ctx, second, "read", contract.TerminalRead{Reference: ref, Cursor: view.End})
	if bytes.Contains(newOutput.Data, []byte("__MCP_PAIRED_PTY__\r\n")) {
		t.Fatalf("cursor replayed terminal bytes: %q", newOutput.Data)
	}
	callMCPPairedTerminal(t, ctx, second, "close", ref)
	awaitMCPPairedTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "closed" })
	released, err := caller.ReleaseTerminal(ctx, ref)
	if err != nil || released.State != "closed" || released.Reference != ref || len(released.Data) != 0 {
		t.Fatalf("unexpected release result: %+v, %v", released, err)
	}
}

func callMCPPairedTerminal(t *testing.T, ctx context.Context, session *mcp.ClientSession, action string, input any) contract.TerminalView {
	t.Helper()
	return callWorkflowMCP[struct{ Result contract.TerminalView }](t, ctx, session, "dockpipe.terminal."+action, input).Result
}

func awaitMCPPairedTerminal(t *testing.T, ctx context.Context, session *mcp.ClientSession, ref contract.TerminalReference, condition func(contract.TerminalView) bool) contract.TerminalView {
	t.Helper()
	for ctx.Err() == nil {
		output := callMCPPairedTerminal(t, ctx, session, "poll", contract.TerminalRead{Reference: ref})
		if condition(output) {
			return output
		}
		select {
		case <-ctx.Done():
		case <-time.After(70 * time.Millisecond):
		}
	}
	t.Fatalf("terminal did not reach the expected state: %v", ctx.Err())
	return contract.TerminalView{}
}

func startMCPPairedTerminalFixture(t *testing.T, ctx context.Context) string {
	t.Helper()
	workerRoot := filepath.Join(t.TempDir(), "worker")
	permissions := remote.FeaturePermissions{Schema: contract.FeatureVersion, TerminalProfile: &remote.TerminalProfile{Executable: "/bin/sh", Args: []string{"-i"}}, Roots: []remote.FeatureRootPermission{
		{FeatureRoot: contract.FeatureRoot{ID: "project", Name: "Project", Terminal: true}, Path: t.TempDir()},
		{FeatureRoot: contract.FeatureRoot{ID: "private", Name: "Private", Terminal: true}, Path: t.TempDir()},
	}}
	if err := remote.SaveFeaturePermissions(workerRoot, permissions); err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{{Feature: "terminal.host", Roots: []string{"project"}}}
	return startMCPPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
}

func startMCPPairedWorkerFixture(t *testing.T, ctx context.Context, workerRoot, executable string, worker contract.WorkerConfig, grants []contract.AccessGrant) string {
	t.Helper()
	return startMCPPairedFixture(t, ctx, worker, grants, func(ctx context.Context, config contract.WorkerConfig) error {
		if config.Features {
			return remote.RunWorker(ctx, workerRoot, executable, config)
		}
		return remote.RunWorkflowWorker(ctx, workerRoot, executable, config)
	})
}

func startMCPPairedFixture(t *testing.T, ctx context.Context, worker contract.WorkerConfig, grants []contract.AccessGrant, run func(context.Context, contract.WorkerConfig) error, setup ...func(*remote.BrokerState)) string {
	t.Helper()
	brokerKey := newMCPWorkerIdentity(t)
	workerKey := newMCPWorkerIdentity(t)
	sourceKey := newMCPWorkerIdentity(t)
	clientKey := newMCPWorkerIdentity(t)
	workerToken, clientToken := remote.Hash("paired-test-worker"), remote.Hash("paired-test-client")
	source := contract.ConnectionMember{Node: "fixture-caller", Fingerprint: remoteidentity.Fingerprint(sourceKey.PublicKey)}
	destination := contract.ConnectionMember{Node: "fixture-worker", Fingerprint: remoteidentity.Fingerprint(workerKey.PublicKey)}
	state := remote.BrokerState{
		Schema: contract.Version, Identity: &brokerKey, AdminHash: remote.Hash("terminal-test-owner"), Jobs: map[string]contract.Job{},
		Nodes: map[string]remote.Enrollment{
			source.Node:      {TokenHash: remote.Hash("terminal-test-source"), MachineKey: sourceKey.PublicKey},
			destination.Node: {TokenHash: remote.Hash(workerToken), MachineKey: workerKey.PublicKey},
		},
		AccessPolicy: &contract.AccessPolicy{Name: "paired-fixture", Rules: []contract.AccessRule{{
			Source: source, Destination: destination, ClientKey: clientKey.PublicKey, ClientTokenHash: remote.Hash(clientToken),
			Grants: grants,
		}}},
	}
	for _, configure := range setup {
		configure(&state)
	}
	root := filepath.Join(t.TempDir(), "broker")
	if err := remote.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	broker, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(broker)
	t.Cleanup(server.Close)
	scoped, err := remote.NewWorkerClient(contract.WorkerConfig{
		Endpoint: server.URL, Token: clientToken, BrokerKey: brokerKey.PublicKey,
		MachineKey: clientKey.PublicKey, MachinePrivateKey: clientKey.PrivateKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.HTTP.CloseIdleConnections()
	var session remote.ScopedSession
	if err := scoped.Call(ctx, remote.ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	clientState := filepath.Join(t.TempDir(), "scoped")
	if err := remote.WritePrivate(filepath.Join(clientState, "scoped-operator.json"), map[string]any{
		"source": source, "identity": clientKey, "broker_key": brokerKey.PublicKey, "endpoint": server.URL, "token": clientToken,
	}); err != nil {
		t.Fatal(err)
	}
	if err := remote.WritePrivate(filepath.Join(clientState, "scoped-session.json"), session); err != nil {
		t.Fatal(err)
	}
	worker.Schema, worker.Node, worker.Endpoint, worker.Token = contract.Version, destination.Node, server.URL, workerToken
	worker.BrokerKey, worker.MachineKey, worker.MachinePrivateKey = brokerKey.PublicKey, workerKey.PublicKey, workerKey.PrivateKey
	workerCtx, cancelWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- run(workerCtx, worker)
	}()
	t.Cleanup(func() {
		cancelWorker()
		select {
		case err := <-workerDone:
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the paired worker did not stop")
		}
	})
	return clientState
}

func newMCPWorkerIdentity(t *testing.T) remoteidentity.Identity {
	t.Helper()
	identity, err := remoteidentity.New()
	if err != nil || strings.TrimSpace(identity.PublicKey) == "" {
		t.Fatalf("could not generate test identity: %v", err)
	}
	return identity
}
