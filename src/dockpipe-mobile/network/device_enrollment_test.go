package network

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestDeviceEnrollmentRequiresPairingAndScopedGrant(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	owner := testIdentity(t)
	target := testIdentity(t)
	state := remote.BrokerState{
		Schema: contract.Version, Identity: &owner, AdminHash: remote.Hash(testSecret(t)),
		PairingUntil: time.Now().Add(time.Minute),
		Nodes:        map[string]remote.Enrollment{"linux": {MachineKey: target.PublicKey, TokenHash: remote.Hash(testSecret(t))}},
		Jobs:         map[string]contract.Job{},
	}

	root := filepath.Join(t.TempDir(), "broker")
	if err := remote.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	var active atomic.Pointer[remote.Broker]
	loadState := func() {
		t.Helper()
		if err := remote.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
			t.Fatal(err)
		}
		broker, err := remote.NewBroker(root)
		if err != nil {
			t.Fatal(err)
		}
		active.Store(broker)
	}
	loadState()

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		active.Load().ServeHTTP(writer, request)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	server.StartTLS()
	defer server.Close()

	enrollment, err := NewDeviceEnrollment(server.URL, "phone", owner.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	public, err := remote.NewClient(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	public.HTTP = server.Client()
	newScopedClient := func(config contract.WorkerConfig) (*remote.Client, error) {
		client, err := remote.NewWorkerClient(config)
		if err != nil {
			return nil, err
		}
		client.HTTP = server.Client()
		return client, nil
	}

	pending, err := enrollment.request(ctx, public)
	if err != nil || pending.Status != "pending" || pending.Code == "" {
		t.Fatalf("request did not enter the owner approval queue: %s, %v", pending.Status, err)
	}
	retry, err := enrollment.request(ctx, public)
	if err != nil || retry.Code != pending.Code || retry.Status != "pending" {
		t.Fatal("retry did not preserve the pending request")
	}
	wrongBroker := *enrollment
	wrongBroker.BrokerKey = testIdentity(t).PublicKey
	if _, err := wrongBroker.request(ctx, public); err == nil {
		t.Fatal("accepted a pairing response signed by another broker")
	}

	// Load the broker state produced by owner approval. A paired phone still
	// cannot see a single host until the owner installs its client grant.
	state.Nodes[enrollment.Node] = remote.Enrollment{
		MachineKey: enrollment.Device.PublicKey, TokenHash: remote.Hash(enrollment.DeviceToken),
	}
	loadState()
	approved, err := enrollment.request(ctx, public)
	if err != nil || approved.Status != "pending" {
		t.Fatalf("paired device without grants did not enter access review: %s, %v", approved.Status, err)
	}
	if session, _, _, err := enrollment.activate(ctx, newScopedClient); session != nil || err == nil {
		t.Fatal("pairing alone granted a scoped session")
	}

	state.AccessPolicy = &contract.AccessPolicy{Name: "phone", Rules: []contract.AccessRule{{
		Source:    contract.ConnectionMember{Node: enrollment.Node, Fingerprint: remoteidentity.Fingerprint(enrollment.Device.PublicKey)},
		ClientKey: pending.Client.Key, ClientTokenHash: pending.Client.TokenHash,
		Destination: contract.ConnectionMember{Node: "linux", Fingerprint: remoteidentity.Fingerprint(target.PublicKey)},
		Grants:      []contract.AccessGrant{{Feature: "monitoring.system"}},
	}}}
	loadState()

	confirmed, err := enrollment.request(ctx, public)
	if err != nil || confirmed.Status != "approved" {
		t.Fatalf("device with grants could not confirm pairing: %s, %v", confirmed.Status, err)
	}

	session, visible, saved, err := enrollment.activate(ctx, newScopedClient)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(saved)
	if len(visible) != 1 || visible[0].Name != "linux" || session.CanTestHostApproval() {
		t.Fatal("the phone did not get precisely the scoped network access")
	}
	if err := session.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := signIn(ctx, server.URL, saved, newScopedClient); err != nil {
		t.Fatalf("could not resume from the scoped enrollment after sign-out: %v", err)
	}
}
