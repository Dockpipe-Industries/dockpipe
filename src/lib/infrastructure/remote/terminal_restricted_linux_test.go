//go:build linux && (amd64 || arm64)

package remote

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/infrastructure/terminalsession"
)

func TestRestrictedTerminalBrokerToWorker(t *testing.T) {
	busybox, err := os.ReadFile("/usr/bin/busybox")
	if err != nil {
		if os.Getenv("DOCKPIPE_REQUIRE_TERMINAL_ISOLATION") == "1" {
			t.Fatalf("required BusyBox fixture is unavailable: %v", err)
		}
		t.Skip("requires a statically linked BusyBox shell")
	}

	broker, admin, worker, config, state, permissions, _ := featureFixture(t)
	worker.HTTP.Transport = &featureDisconnectTransport{RoundTripper: worker.HTTP.Transport}
	runtimeRoot := t.TempDir()
	for _, name := range []string{"bin", "dev", "proc", "tmp", "run", "home", "workspace"} {
		if err := os.Mkdir(filepath.Join(runtimeRoot, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "bin", "sh"), busybox, 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	workspace := permissions.Roots[0].Path
	if _, err := terminalsession.RestrictedProvider(ctx, terminalsession.RestrictedProfile{
		RuntimeRoot: runtimeRoot,
		Workspace:   workspace,
	}); err != nil {
		if os.Getenv("DOCKPIPE_REQUIRE_TERMINAL_ISOLATION") != "1" && errors.Is(err, terminalsession.ErrRestrictedUnavailable) {
			t.Skipf("restricted worker unavailable: %v", err)
		}
		t.Fatal(err)
	}

	permissions.RestrictedTerminalRuntime = runtimeRoot
	permissions.Roots[0].RestrictedTerminal = true
	if err := SaveFeaturePermissions(state, permissions); err != nil {
		t.Fatal(err)
	}
	instance, err := Secret()
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- runTerminalWorker(ctx, state, config, worker, instance) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Error("restricted terminal worker did not stop")
		}
	})

	var catalog contract.FeatureCatalog
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		catalogs, err := admin.FeatureCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) == 1 && terminalRootEntry(catalogs[0], "project").RestrictedTerminal {
			catalog = catalogs[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if catalog.TerminalEpoch == "" || terminalRoot(catalog, "project") {
		t.Fatal("expected the broker to advertise only the restricted terminal")
	}

	hostRequest := terminalIntent(t, catalog)
	if _, err := admin.OpenTerminal(ctx, hostRequest); err == nil {
		t.Fatal("host shell opened for restricted folder")
	}
	request := terminalIntent(t, catalog)
	request.Restricted = true
	request.ID, err = request.Digest()
	if err != nil {
		t.Fatal(err)
	}

	sourceIdentity := remoteidentityMustNew(t)
	sourceToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	clientIdentity := remoteidentityMustNew(t)
	clientToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	source := contract.ConnectionMember{Node: "phone", Fingerprint: remoteidentity.Fingerprint(sourceIdentity.PublicKey)}
	destination := contract.ConnectionMember{Node: catalog.Target.Node, Fingerprint: catalog.Target.Fingerprint}
	grant := contract.AccessGrant{Feature: "terminal.restricted", Scope: "limit", Roots: []string{"project"}}
	policy := contract.AccessPolicy{Name: "test-network", Rules: []contract.AccessRule{{
		ClientKey: clientIdentity.PublicKey, ClientTokenHash: Hash(clientToken), Source: source,
		Destination: destination, Grants: []contract.AccessGrant{grant},
	}}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	broker.state.Nodes[source.Node] = Enrollment{TokenHash: Hash(sourceToken), MachineKey: sourceIdentity.PublicKey}
	broker.state.AccessPolicy = &policy
	broker.mutex.Unlock()

	scoped, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: config.Endpoint, Token: clientToken, MachineKey: clientIdentity.PublicKey,
		MachinePrivateKey: clientIdentity.PrivateKey, BrokerKey: config.BrokerKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(scoped.HTTP.CloseIdleConnections)
	var session ScopedSession
	if err := scoped.Call(ctx, ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	scoped.Token = session.Token

	visible, err := scoped.FeatureCatalog(ctx)
	if err != nil || len(visible) != 1 || len(visible[0].Roots) != 1 {
		t.Fatalf("expected the authorized restricted folder: %+v, %v", visible, err)
	}
	if root := visible[0].Roots[0]; !root.RestrictedTerminal || root.Terminal || root.FilesRead || root.FilesWrite {
		t.Fatalf("unexpected grants on restricted folder: %+v", root)
	}
	if _, err := scoped.OpenTerminal(ctx, hostRequest); !errors.Is(err, errAccessDenied) {
		t.Fatalf("expected host shell open to be denied: %v", err)
	}

	if _, err := scoped.OpenTerminal(ctx, request); err != nil {
		t.Fatal(err)
	}
	reference := request.Reference()
	input := contract.TerminalInput{Reference: reference, Sequence: 1, Data: []byte(
		"test -t 0 && test \"$PWD\" = /workspace && printf '__%s__\\n' RESTRICTED_REMOTE_PTY\n",
	)}
	if _, err := scoped.InputTerminal(ctx, input); err != nil {
		t.Fatal(err)
	}
	awaitTerminal(t, scoped, reference, func(view contract.TerminalView) bool {
		return view.AckSequence == 1 && bytes.Contains(view.Data, []byte("__RESTRICTED_REMOTE_PTY__\r\n"))
	})
	if _, err := scoped.CloseTerminal(ctx, reference); err != nil {
		t.Fatal(err)
	}
	awaitTerminal(t, scoped, reference, func(view contract.TerminalView) bool { return view.State == "closed" })
}
