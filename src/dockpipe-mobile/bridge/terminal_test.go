//go:build cgo

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestTerminalRejectsOperationsFromAnotherPane(t *testing.T) {
	session := &network.Session{}
	active := &network.MobileTerminal{}
	connection.session = session
	mobileTerminal.handle = active
	mobileTerminal.session = session
	mobileTerminal.owner = "active-pane"
	t.Cleanup(func() {
		connection.session = nil
		mobileTerminal.handle, mobileTerminal.session, mobileTerminal.owner = nil, nil, ""
	})

	for _, action := range []string{"poll", "input", "resize", "close"} {
		result := terminalOperation(t.Context(), terminalIntent{Action: action, Owner: "stale-pane"})
		if result.State != "closed" || result.Active || result.Waiting || len(result.Data) != 0 {
			t.Fatalf("%s returned active terminal state to another pane: %+v", action, result)
		}
		if result.InputNotSent != (action == "input") {
			t.Fatalf("%s returned incorrect input dispatch status", action)
		}
		if mobileTerminal.handle != active || mobileTerminal.owner != "active-pane" {
			t.Fatalf("%s altered the current terminal", action)
		}
	}
}

func TestMobileTerminalOpenIsBoundToQueuedSession(t *testing.T) {
	connection.Lock()
	original := connection.session
	setMobileSession(&network.Session{})
	first := uint64(DockpipeMobileTerminalSession())
	setMobileSession(nil)
	signedOut := uint64(DockpipeMobileTerminalSession())
	setMobileSession(&network.Session{})
	replacement := uint64(DockpipeMobileTerminalSession())
	connection.Unlock()
	t.Cleanup(func() {
		connection.Lock()
		setMobileSession(original)
		connection.Unlock()
	})

	if first == 0 || signedOut != 0 || replacement == 0 || replacement == first {
		t.Fatal("terminal dispatch generation did not track session replacement")
	}
	for _, generation := range []uint64{first, signedOut} {
		result := terminalOperation(t.Context(), terminalIntent{Action: "open", Owner: "test-pane", SessionGeneration: generation})
		if result.Active || result.Message != "the network session changed before terminal open" {
			t.Fatalf("stale terminal intent reached the replacement session: %+v", result)
		}
	}
	result := terminalOperation(t.Context(), terminalIntent{
		Action: "open", Owner: "test-pane", SessionGeneration: replacement, Container: "and-a-container", Root: "and-a-root",
	})
	if result.Active || result.Message != "select a workspace or an exact container for the terminal" {
		t.Fatalf("the current terminal intent did not reach existing validation: %+v", result)
	}
}

func TestMobileRefreshReleasesConnectionWhileRequestWaits(t *testing.T) {
	newIdentity := func() remoteidentity.Identity {
		t.Helper()
		identity, err := remoteidentity.New()
		if err != nil {
			t.Fatal(err)
		}
		return identity
	}
	brokerKey, phoneKey, sourceKey, targetKey := newIdentity(), newIdentity(), newIdentity(), newIdentity()
	token, err := remote.Secret()
	if err != nil {
		t.Fatal(err)
	}
	source := contract.ConnectionMember{Node: "phone", Fingerprint: remoteidentity.Fingerprint(sourceKey.PublicKey)}
	target := contract.ConnectionMember{Node: "worker", Fingerprint: remoteidentity.Fingerprint(targetKey.PublicKey)}
	brokerState := remote.BrokerState{
		Schema: contract.Version, Identity: &brokerKey, AdminHash: remote.Hash("operator fixture"), Jobs: map[string]contract.Job{},
		Nodes: map[string]remote.Enrollment{
			source.Node: {MachineKey: sourceKey.PublicKey, TokenHash: remote.Hash(source.Node)},
			target.Node: {MachineKey: targetKey.PublicKey, TokenHash: remote.Hash(target.Node)},
		},
		AccessPolicy: &contract.AccessPolicy{Name: "test", Rules: []contract.AccessRule{{
			Source: source, Destination: target, ClientKey: phoneKey.PublicKey, ClientTokenHash: remote.Hash(token),
			Grants: []contract.AccessGrant{{Feature: "monitoring.system"}},
		}}},
	}
	root := filepath.Join(t.TempDir(), "broker")
	if err := remote.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	if err := remote.WritePrivate(filepath.Join(root, "broker.json"), brokerState); err != nil {
		t.Fatal(err)
	}
	broker, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}

	var block atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if block.Load() && request.URL.Path == "/v1/nodes" {
			close(entered)
			select {
			case <-request.Context().Done():
				return
			case <-release:
			}
		}
		broker.ServeHTTP(writer, request)
	}))
	defer server.Close()
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()

	enrollment, err := json.Marshal(network.Invitation{
		Schema: network.InvitationSchema, Endpoint: server.URL, Token: token, BrokerKey: brokerKey.PublicKey,
		Identity: phoneKey, TestCertificate: server.Certificate().Raw,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clear(enrollment)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session, _, err := network.Unlock(ctx, server.URL, enrollment)
	if err != nil {
		t.Fatal(err)
	}
	connection.Lock()
	setMobileSession(session)
	connection.Unlock()
	t.Cleanup(func() {
		connection.Lock()
		setMobileSession(nil)
		connection.Unlock()
	})

	block.Store(true)
	done := make(chan struct{})
	var view state
	var refreshErr error
	go func() {
		view, refreshErr = refreshMobileState()
		close(done)
	}()
	defer func() {
		unblock()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("refresh did not exit after releasing the fixture")
		}
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatalf("refresh never reached the fixture: %v", ctx.Err())
	}

	if !connection.TryLock() {
		t.Fatal("refresh held the connection lock while awaiting a broker reply")
	}
	replacement := &network.Session{}
	setMobileSession(replacement)
	connection.Unlock()
	unblock()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("refresh did not complete: %v", ctx.Err())
	}

	if refreshErr == nil || refreshErr.Error() != "the network changed while environments were refreshing" || len(view.Environments) != 0 {
		t.Fatalf("stale refresh returned view %+v and error %v", view, refreshErr)
	}

	connection.Lock()
	defer connection.Unlock()
	if connection.session != replacement {
		t.Fatal("an earlier refresh mutated the replacement session")
	}
}

func TestQueuedRequestsRejectReplacementSession(t *testing.T) {
	connection.Lock()
	original := connection.session
	setMobileSession(&network.Session{})
	staleGeneration := connection.generation
	setMobileSession(nil)
	setMobileSession(&network.Session{})
	connection.Unlock()
	t.Cleanup(func() {
		connection.Lock()
		setMobileSession(original)
		connection.Unlock()
	})

	for _, action := range []string{"list", "launch", "retry", "retry-current", "status"} {
		for _, generation := range []uint64{0, staleGeneration} {
			reply := appOperation(profileIntent{Action: action, SessionGeneration: generation})
			if reply.Message != "the network changed before the app request started" {
				t.Fatalf("%s accepted stale session generation %d: %+v", action, generation, reply)
			}
		}
	}
	for _, action := range []string{
		"catalog", "history", "run", "retry", "status", "cancel",
		"enrollment-available", "enrollment-begin", "enrollment-finish",
		"approval-push", "approval-inbox", "binding-review", "binding-challenge", "binding-approve", "binding-deny",
	} {
		reply := workflowOperation(workflowIntent{profileIntent: profileIntent{Action: action, SessionGeneration: staleGeneration}})
		if reply.Message != "the network changed before the workflow request started" {
			t.Fatalf("workflow %s accepted a stale session: %+v", action, reply)
		}
	}
	for _, catalog := range []bool{false, true} {
		reply := resourceOperation(resourceRequest{Catalog: catalog, SessionGeneration: staleGeneration})
		if reply.Message != "the network changed before the resource request started" {
			t.Fatalf("resource catalog=%t accepted a stale session: %+v", catalog, reply)
		}
	}
}

func TestPairingRollbackCannotDetachReplacementSession(t *testing.T) {
	original := &network.Session{}
	replacement := &network.Session{}

	connection.Lock()
	setMobileSession(original)
	staleGeneration := connection.generation
	setMobileSession(nil)
	setMobileSession(replacement)
	currentGeneration := connection.generation
	connection.Unlock()
	t.Cleanup(func() {
		connection.Lock()
		setMobileSession(nil)
		connection.Unlock()
	})

	for _, generation := range []uint64{0, staleGeneration} {
		session, err := detachPairingSession(generation)
		if session != nil || err == nil {
			t.Fatalf("generation %d detached a session: %+v, %v", generation, session, err)
		}

		connection.Lock()
		currentSession, generationAfterRollback := connection.session, connection.generation
		connection.Unlock()
		if currentSession != replacement || generationAfterRollback != currentGeneration {
			t.Fatal("stale pairing rollback changed the replacement session")
		}
	}

	session, err := detachPairingSession(currentGeneration)
	if err != nil || session != replacement {
		t.Fatalf("matching generation returned %p, %v, want %p", session, err, replacement)
	}
}

func TestPreparedSignOutCannotDetachReplacementSession(t *testing.T) {
	connection.Lock()
	original := connection.session
	setMobileSession(&network.Session{})
	prepared := DockpipeMobileTerminalSession()
	replacement := &network.Session{}
	setMobileSession(replacement)
	connection.Unlock()
	t.Cleanup(func() {
		connection.Lock()
		setMobileSession(original)
		connection.Unlock()
	})

	reply := DockpipeMobileSignOut(prepared)
	DockpipeMobileFree(reply)

	connection.Lock()
	defer connection.Unlock()
	if connection.session != replacement {
		t.Fatal("stale sign-out detached the replacement session")
	}
}
