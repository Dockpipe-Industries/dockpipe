package network

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func mobileDesktopFixture(t *testing.T, ctx context.Context, allowControl bool) (*Session, *remote.Client, contract.DesktopCatalog) {
	t.Helper()
	brokerIdentity := testIdentity(t)
	phoneIdentity := testIdentity(t)
	workerIdentity := testIdentity(t)
	otherIdentity := testIdentity(t)
	phoneToken, workerToken, otherToken := testSecret(t), testSecret(t), testSecret(t)
	fingerprint := remoteidentity.Fingerprint(workerIdentity.PublicKey)
	otherFingerprint := remoteidentity.Fingerprint(otherIdentity.PublicKey)
	workerMember := contract.ConnectionMember{Node: "worker", Fingerprint: fingerprint}
	otherMember := contract.ConnectionMember{Node: "desktop-without-grant", Fingerprint: otherFingerprint}
	grants := []contract.AccessGrant{{Feature: "desktop.view"}}
	if allowControl {
		grants = append(grants, contract.AccessGrant{Feature: "desktop.control"})
	}
	policy := contract.AccessPolicy{Name: "desktop-test", Rules: []contract.AccessRule{{
		Source: otherMember, Destination: workerMember, ClientKey: phoneIdentity.PublicKey,
		ClientTokenHash: remote.Hash(phoneToken), Grants: grants,
	}}}

	root := filepath.Join(t.TempDir(), "broker")
	if err := remote.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	state := remote.BrokerState{
		Schema: contract.Version, Identity: &brokerIdentity, AdminHash: remote.Hash(testSecret(t)),
		Nodes: map[string]remote.Enrollment{
			workerMember.Node: {MachineKey: workerIdentity.PublicKey, TokenHash: remote.Hash(workerToken)},
			otherMember.Node:  {MachineKey: otherIdentity.PublicKey, TokenHash: remote.Hash(otherToken)},
		},
		Jobs: map[string]contract.Job{}, AccessPolicy: &policy,
	}
	if err := remote.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	broker, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(broker)
	server.StartTLS()
	t.Cleanup(server.Close)
	t.Cleanup(broker.CloseDesktopRelays)

	invitation, err := json.Marshal(Invitation{
		Schema: InvitationSchema, Endpoint: server.URL, Token: phoneToken, BrokerKey: brokerIdentity.PublicKey,
		Identity: phoneIdentity, TestCertificate: server.Certificate().Raw,
	})
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := signIn(ctx, server.URL, invitation, remote.NewWorkerClient)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.client.HTTP.CloseIdleConnections)

	publish := func(member contract.ConnectionMember, identity remoteidentity.Identity, token string) (*remote.Client, contract.DesktopCatalog) {
		t.Helper()
		worker, err := remote.NewWorkerClient(contract.WorkerConfig{
			Endpoint: server.URL, Token: token, BrokerKey: brokerIdentity.PublicKey,
			Node: member.Node, MachineKey: identity.PublicKey, MachinePrivateKey: identity.PrivateKey,
		})
		if err != nil {
			t.Fatal(err)
		}
		worker.HTTP.Transport = server.Client().Transport.(*http.Transport).Clone()
		t.Cleanup(worker.HTTP.CloseIdleConnections)

		catalog := contract.DesktopCatalog{
			Schema: contract.DesktopVersion, View: true, Input: true,
			Target:   contract.FeatureTarget{Node: member.Node, Fingerprint: member.Fingerprint, Generation: remote.Hash("owner-policy")},
			Provider: contract.DesktopProvider{ID: "fixture", Version: "1", Artifact: remote.Hash("provider")},
		}
		exchange := contract.DesktopExchange{Schema: contract.DesktopVersion, Catalog: catalog}
		result, err := worker.ExchangeDesktop(ctx, exchange)
		if err != nil {
			t.Fatal(err)
		}
		exchange.Epoch = result.Epoch
		if _, err := worker.ExchangeDesktop(ctx, exchange); err != nil {
			t.Fatal(err)
		}
		catalog.Epoch = result.Epoch
		return worker, catalog
	}

	publish(otherMember, otherIdentity, otherToken)
	worker, catalog := publish(workerMember, workerIdentity, workerToken)
	return session, worker, catalog
}
