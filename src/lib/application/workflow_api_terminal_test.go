//go:build linux

package application

import (
	"bytes"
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

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTPairedTerminalLifecycle(t *testing.T) {
	testRESTTerminalLifecycle(t, true)
}

func TestRESTEmbeddedTerminalLifecycle(t *testing.T) {
	testRESTTerminalLifecycle(t, false)
}

func testRESTTerminalLifecycle(t *testing.T, paired bool) {
	t.Helper()
	const callerToken = "fixture-terminal-caller-0000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-terminal-operator-000000000000")
	ctx, stop := context.WithTimeout(t.Context(), 18*time.Second)
	defer stop()
	workspace := t.TempDir()
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	config := workflowCapabilityConfig{Enable: []string{"terminal"}}
	root := "workspace"
	if paired {
		config.ScopedState = startPairedTerminalFixture(t, ctx)
		root = "project"
	} else {
		config.LocalTerminal = &remote.TerminalProfile{Executable: "/bin/sh", Args: []string{"-i"}}
		config.ScopedState = t.TempDir()
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capabilities, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	first := api.NewClient(base, callerToken, nil)
	var targets []api.TerminalTarget
	for len(targets) == 0 && ctx.Err() == nil {
		targets = callWorkflowCapability[[]api.TerminalTarget](t, ctx, first, "dockpipe.terminal.catalog", struct{}{})
		if len(targets) == 0 {
			select {
			case <-ctx.Done():
			case <-time.After(70 * time.Millisecond):
			}
		}
	}
	if len(targets) != 1 || len(targets[0].Roots) != 1 || targets[0].Roots[0].ID != root {
		t.Fatalf("wrong scoped terminal catalog: %+v", targets)
	}
	captured := targets[0]
	caller := api.NewClient(base, callerToken, nil)
	sdkTargets, err := caller.TerminalCatalog(ctx)
	if err != nil || len(sdkTargets) != 1 || sdkTargets[0].Target != captured.Target || sdkTargets[0].Epoch != captured.Epoch {
		t.Fatalf("REST SDK did not return the REST capability target: %+v, %v", sdkTargets, err)
	}
	if !paired {
		fromLocal, err := caller.TerminalCatalogFrom(ctx, api.CatalogRequest{Source: "local"})
		if err != nil || len(fromLocal) != 1 || fromLocal[0].Target != captured.Target {
			t.Fatalf("local terminal was unavailable without paired state: %+v, %v", fromLocal, err)
		}
		if _, err := caller.TerminalCatalogFrom(ctx, api.CatalogRequest{Source: "paired"}); err == nil {
			t.Fatal("explicit paired catalog concealed a pairing error")
		}
	}
	_, err = caller.PrepareTerminal(ctx, api.TerminalOpenInput{Target: captured.Target, Epoch: captured.Epoch, Root: "private", Columns: 80, Rows: 24})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	stale := captured.Target
	stale.Generation = remote.Hash("stale terminal generation")
	_, err = caller.PrepareTerminal(ctx, api.TerminalOpenInput{Target: stale, Epoch: captured.Epoch, Root: root, Columns: 80, Rows: 24})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	intent := callWorkflowCapability[contract.TerminalOpen](t, ctx, first, "dockpipe.terminal.prepare", api.TerminalOpenInput{
		Target: captured.Target, Epoch: captured.Epoch, Root: root, Columns: 80, Rows: 24,
	})
	if err := intent.Validate(); err != nil {
		t.Fatal(err)
	}
	opened := callRESTTerminal(t, ctx, first, "open", intent)
	if opened.Reference != intent.Reference() || opened.State != "queued" && opened.State != "opening" && opened.State != "running" {
		t.Fatalf("unexpected open result: %+v", opened)
	}
	second := api.NewClient(base, callerToken, nil)
	ref := opened.Reference
	awaitRESTTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "running" })
	if _, err := caller.ResizeTerminal(ctx, contract.TerminalResize{Reference: ref, Columns: 111, Rows: 37}); err != nil {
		t.Fatal(err)
	}
	command := "stty size; printf '__%s__\\n' MCP_TERMINAL_PTY"
	if !paired {
		command = `test -z "$DOCKPIPE_API_TOKEN$DOCKPIPE_API_OPERATOR_TOKEN" && pwd && ` + command
	}
	callRESTTerminal(t, ctx, second, "input", contract.TerminalInput{
		Reference: ref, Sequence: 1, Data: []byte(command + "\n"),
	})
	view := awaitRESTTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool {
		return view.AckSequence == 1 && bytes.Contains(view.Data, []byte("__MCP_TERMINAL_PTY__\r\n"))
	})
	if !bytes.Contains(view.Data, []byte("37 111\r\n")) {
		t.Fatalf("worker did not apply the requested resize: %q", view.Data)
	}
	if !paired && !bytes.Contains(view.Data, []byte(workspace+"\r\n")) {
		t.Fatalf("embedded terminal did not start within the serving workspace: %q", view.Data)
	}
	newOutput := callRESTTerminal(t, ctx, second, "read", contract.TerminalRead{Reference: ref, Cursor: view.End})
	if bytes.Contains(newOutput.Data, []byte("__MCP_TERMINAL_PTY__\r\n")) {
		t.Fatalf("cursor replayed terminal bytes: %q", newOutput.Data)
	}
	callRESTTerminal(t, ctx, second, "close", ref)
	awaitRESTTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "closed" })
	released, err := caller.ReleaseTerminal(ctx, ref)
	if err != nil || released.State != "closed" || released.Reference != ref || len(released.Data) != 0 {
		t.Fatalf("unexpected release result: %+v, %v", released, err)
	}
	if !paired {
		review, err := caller.Validate(ctx, api.ValidateRequest{YAML: "name: terminal-coexistence\nsteps:\n  - kind: host\n    cmd: echo fixture-workflow\n"})
		if err != nil || review.RevisionID == "" {
			t.Fatalf("the embedded terminal gateway could not validate a workflow: %+v, %v", review, err)
		}
		operator := api.NewClient(base, "fixture-terminal-operator-000000000000", nil)
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		run, err := caller.Start(ctx, api.StartRequest{
			RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "terminal-coexistence",
		})
		if err != nil {
			t.Fatal(err)
		}
		if result := waitRESTRun(t, ctx, caller, run.ID); result.Status != "succeeded" || result.Output != "fixture-workflow\n" {
			t.Fatalf("workflow did not complete on the worker also serving terminals: %+v", result)
		}
	}
}

func callRESTTerminal(t *testing.T, ctx context.Context, session *api.Client, action string, input any) contract.TerminalView {
	t.Helper()
	return callWorkflowCapability[contract.TerminalView](t, ctx, session, "dockpipe.terminal."+action, input)
}

func awaitRESTTerminal(t *testing.T, ctx context.Context, session *api.Client, ref contract.TerminalReference, condition func(contract.TerminalView) bool) contract.TerminalView {
	t.Helper()
	for ctx.Err() == nil {
		output := callRESTTerminal(t, ctx, session, "poll", contract.TerminalRead{Reference: ref})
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

func startPairedTerminalFixture(t *testing.T, ctx context.Context) string {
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
	return startPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
}

func startPairedWorkerFixture(t *testing.T, ctx context.Context, workerRoot, executable string, worker contract.WorkerConfig, grants []contract.AccessGrant) string {
	t.Helper()
	return startPairedFixture(t, ctx, worker, grants, func(ctx context.Context, config contract.WorkerConfig) error {
		if config.Features {
			return remote.RunWorker(ctx, workerRoot, executable, config)
		}
		return remote.RunWorkflowWorker(ctx, workerRoot, executable, config)
	})
}

func startPairedFixture(t *testing.T, ctx context.Context, worker contract.WorkerConfig, grants []contract.AccessGrant, run func(context.Context, contract.WorkerConfig) error, setup ...func(*remote.BrokerState)) string {
	t.Helper()
	brokerKey := newWorkerIdentity(t)
	workerKey := newWorkerIdentity(t)
	sourceKey := newWorkerIdentity(t)
	clientKey := newWorkerIdentity(t)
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

func newWorkerIdentity(t *testing.T) remoteidentity.Identity {
	t.Helper()
	identity, err := remoteidentity.New()
	if err != nil || strings.TrimSpace(identity.PublicKey) == "" {
		t.Fatalf("could not generate test identity: %v", err)
	}
	return identity
}

func TestRESTEmbeddedTerminalWorkerIdentitySurvivesRestart(t *testing.T) {
	const callerToken = "fixture-persistent-terminal-caller-000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-persistent-terminal-operator-0000")
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	workspace := t.TempDir()
	state := filepath.Join(t.TempDir(), "worker-state")
	configPath := filepath.Join(t.TempDir(), "capabilities.json")
	writeConfig := func(statePath string) {
		t.Helper()
		config := workflowCapabilityConfig{
			Enable: []string{"terminal"}, LocalTerminalState: statePath,
			LocalTerminal: &remote.TerminalProfile{Executable: "/bin/sh", Args: []string{"-i"}},
		}
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(configPath, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(filepath.Join(workspace, "unsafe-state"))
	if _, err := loadWorkflowCapabilities(workspace, configPath); err == nil {
		t.Fatal("terminal state could overlap its served workspace")
	}
	writeConfig(state)

	args := []string{"--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", configPath}
	endpoint, shutdown := startWorkflowAPITestServer(t, ctx, args...)
	first := api.NewClient(endpoint, callerToken, nil)
	initial, err := first.TerminalCatalog(ctx)
	if err != nil || len(initial) != 1 || initial[0].Epoch == "" {
		t.Fatalf("first embedded terminal target unavailable: %+v, %v", initial, err)
	}
	shutdown()

	endpoint, _ = startWorkflowAPITestServer(t, ctx, args...)
	second := api.NewClient(endpoint, callerToken, nil)
	restarted, err := second.TerminalCatalog(ctx)
	if err != nil || len(restarted) != 1 || restarted[0].Target.Fingerprint != initial[0].Target.Fingerprint ||
		restarted[0].Target.Generation == initial[0].Target.Generation || restarted[0].Epoch == initial[0].Epoch {
		t.Fatalf("worker identity did not survive with a fresh generation and epoch: %+v, %+v, %v", initial, restarted, err)
	}
	current := api.TerminalOpenInput{
		Target: restarted[0].Target, Epoch: restarted[0].Epoch, Root: "workspace", Columns: 80, Rows: 24,
	}
	if _, err := second.PrepareTerminal(ctx, current); err != nil {
		t.Fatalf("current terminal identity and epoch were rejected: %v", err)
	}

	staleTarget := current
	staleTarget.Target = initial[0].Target
	_, err = second.PrepareTerminal(ctx, staleTarget)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	staleEpoch := current
	staleEpoch.Epoch = initial[0].Epoch
	_, err = second.PrepareTerminal(ctx, staleEpoch)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
}

func TestRESTEmbeddedContainerTerminalRejectsWorkspaceGrantConfiguration(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, "capabilities.json")
	data, err := json.Marshal(workflowCapabilityConfig{
		Enable: []string{"terminal"}, LocalContainerTerminals: []string{strings.Repeat("a", 64)},
		LocalTerminalState: filepath.Join(t.TempDir(), "terminal-state"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	const denial = "local_container_terminals requires a capability configuration outside the served workspace"
	if _, err := loadWorkflowCapabilities(workspace, path); err == nil || err.Error() != denial {
		t.Fatalf("expected the workspace-owned grant to be rejected: %v", err)
	}

	outside := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.Rename(path, outside); err != nil {
		t.Fatal(err)
	}
	if _, err := loadWorkflowCapabilities(workspace, outside); err != nil {
		t.Fatalf("the same grant should load from an operator-owned path: %v", err)
	}
}
