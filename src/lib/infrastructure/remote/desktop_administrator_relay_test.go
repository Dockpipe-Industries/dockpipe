package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestDesktopAdministratorApprovalAndDedicatedRelay(t *testing.T) {
	t.Run("owner", func(t *testing.T) { verifyDesktopAdministratorRelay(t, false) })
	t.Run("delegated", func(t *testing.T) { verifyDesktopAdministratorRelay(t, true) })
}

func verifyDesktopAdministratorRelay(t *testing.T, delegated bool) {
	t.Helper()
	broker, owner, worker, config, _, _, catalog := desktopFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	viewer := owner
	var ordinaryGrants, administratorGrants []contract.AccessGrant
	var rule contract.AccessRule
	apply := func(grants []contract.AccessGrant) {
		t.Helper()
		rule.Grants = grants
		change := accessPolicyChange{Policy: contract.AccessPolicy{Name: "fleet", Rules: []contract.AccessRule{rule}}}
		var preview struct {
			Digest   string                 `json:"digest"`
			Policy   contract.AccessPolicy  `json:"policy"`
			Previous *contract.AccessPolicy `json:"previous"`
		}
		if err := owner.Call(ctx, "/v1/access-policy-preview", change, &preview); err != nil {
			t.Fatal(err)
		}
		change.ExpectedDigest = preview.Digest
		if err := owner.Call(ctx, "/v1/access-policy-apply", change, nil); err != nil {
			t.Fatal(err)
		}
	}
	if delegated {
		sourceKey := remoteidentityMustNew(t)
		clientKey := remoteidentityMustNew(t)
		secret, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		rule = contract.AccessRule{
			Source:          contract.ConnectionMember{Node: "viewer", Fingerprint: remoteidentity.Fingerprint(sourceKey.PublicKey)},
			ClientKey:       clientKey.PublicKey,
			ClientTokenHash: Hash(secret),
			Destination:     contract.ConnectionMember{Node: catalog.Target.Node, Fingerprint: catalog.Target.Fingerprint},
		}
		broker.mutex.Lock()
		broker.state.Nodes[rule.Source.Node] = Enrollment{TokenHash: Hash("viewer enrollment"), MachineKey: sourceKey.PublicKey}
		broker.mutex.Unlock()
		ordinaryGrants = []contract.AccessGrant{{Feature: "desktop.view"}, {Feature: "desktop.control"}}
		administratorGrants = append(ordinaryGrants, contract.AccessGrant{Feature: "desktop.administrator-input"})
		apply(ordinaryGrants)
		viewer, err = NewWorkerClient(contract.WorkerConfig{Endpoint: owner.Endpoint, Token: secret, BrokerKey: config.BrokerKey,
			MachineKey: clientKey.PublicKey, MachinePrivateKey: clientKey.PrivateKey})
		if err != nil {
			t.Fatal(err)
		}
		defer viewer.HTTP.CloseIdleConnections()
		var session ScopedSession
		if err := viewer.Call(ctx, ScopedSignInPath, struct{}{}, &session); err != nil {
			t.Fatal(err)
		}
		viewer.Token = session.Token
	}
	desktop := desktopIntent(t, catalog)
	if _, err := viewer.OpenDesktop(ctx, desktop); err != nil {
		t.Fatal(err)
	}
	viewerPin := Hash("administrator relay viewer")
	servicePin := Hash("administrator relay service")
	if _, err := viewer.SignalDesktop(ctx, contract.DesktopSignal{
		Reference: desktop.Reference(), Sequence: 1, Type: "binding", Fingerprint: viewerPin,
	}); err != nil {
		t.Fatal(err)
	}
	exchange := contract.DesktopExchange{Schema: contract.DesktopVersion, Epoch: catalog.Epoch, Catalog: catalog}
	if _, err := worker.ExchangeDesktop(ctx, exchange); err != nil {
		t.Fatal(err)
	}
	exchange.Reports = []contract.DesktopReport{{Reference: desktop.Reference(), State: "running", Ack: 1}}
	if _, err := worker.ExchangeDesktop(ctx, exchange); err != nil {
		t.Fatal(err)
	}

	node := catalog.Target.Node
	key, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	token, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.SetDesktopAdministratorService(catalog.Target, key.PublicKey); err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	broker.desktops.administratorKeys[node] = desktopAdministratorService{
		fingerprint: catalog.Target.Fingerprint, key: key.PublicKey, tokenHash: Hash(token),
	}
	broker.mutex.Unlock()

	service, err := NewClient(viewer.Endpoint, token)
	if err != nil {
		t.Fatal(err)
	}
	service.BrokerKey = broker.state.Identity.PublicKey
	ordinary, err := NewClient(viewer.Endpoint, config.Token)
	if err != nil {
		t.Fatal(err)
	}
	ordinary.BrokerKey = service.BrokerKey
	if _, err := ordinary.PollDesktopAdministratorService(ctx, contract.DesktopAdministratorServiceRequest{Node: node}); err == nil {
		t.Fatal("ordinary worker credential polled administrator requests")
	}

	catalogBefore, err := viewer.DesktopCatalog(ctx)
	if err != nil || len(catalogBefore) != 1 || catalogBefore[0].AdministratorInput {
		t.Fatalf("unavailable console service advertised a UI capability: %v", err)
	}
	if pending, err := service.PollDesktopAdministratorService(ctx, contract.DesktopAdministratorServiceRequest{Node: node}); err != nil || pending != nil {
		t.Fatalf("service polling without a request: pending=%v error=%v", pending, err)
	}
	ref := desktop.Reference()
	if delegated {
		catalogs, err := viewer.DesktopCatalog(ctx)
		if err != nil || len(catalogs) != 1 || catalogs[0].AdministratorInput {
			t.Fatalf("ordinary control advertised administrator input: %+v, %v", catalogs, err)
		}
		if _, err := viewer.DesktopAdministratorApproval(ctx, contract.DesktopAdministratorApprovalRequest{Reference: ref, Start: true}); err == nil {
			t.Fatal("ordinary control could request administrator input")
		}
		apply(administratorGrants)
	}
	catalogAfter, err := viewer.DesktopCatalog(ctx)
	if err != nil || len(catalogAfter) != 1 || !catalogAfter[0].AdministratorInput {
		t.Fatalf("live console service did not advertise its UI capability: %v", err)
	}

	started, err := viewer.DesktopAdministratorApproval(ctx, contract.DesktopAdministratorApprovalRequest{Reference: ref, Start: true})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := service.PollDesktopAdministratorService(ctx, contract.DesktopAdministratorServiceRequest{Node: node})
	if err != nil || pending == nil || pending.Reference != ref || pending.Operator != started.Operator ||
		pending.ViewerFingerprint != viewerPin {
		t.Fatalf("unexpected console approval request: %+v, %v", pending, err)
	}

	consent := contract.DesktopAdministratorConsent{
		Schema: contract.DesktopAdministratorConsentVersion, Reference: ref, Challenge: Hash("console prompt approval"),
		Operator: pending.Operator, PeerFingerprint: viewerPin, ServiceFingerprint: servicePin,
		WindowsUserSID: "S-1-5-21-1-2-3-1000", WindowsSession: 4, Deadline: desktop.Deadline.UnixMilli(),
	}
	payload, err := json.Marshal(consent)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := key.Sign(administratorSignedMessage(contract.DesktopAdministratorConsentVersion, payload))
	if err != nil {
		t.Fatal(err)
	}
	envelope := contract.DesktopAdministratorEnvelope{Payload: payload, Signature: signature}
	if _, err := viewer.GrantDesktopAdministratorInput(ctx, envelope); err == nil {
		t.Fatal("viewer skipped the protected service approval reply")
	}
	if _, err := service.PollDesktopAdministratorService(ctx, contract.DesktopAdministratorServiceRequest{
		Node: node, ReplyTo: &ref, Consent: &envelope,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.GrantDesktopAdministratorInput(ctx, envelope); err != nil {
		t.Fatal(err)
	}

	request := contract.DesktopRelayRequest{
		Reference: ref, Role: "worker", LocalFingerprint: servicePin, PeerFingerprint: viewerPin,
	}
	if _, err := ordinary.DesktopAdministratorRelayTicket(ctx, request); err == nil {
		t.Fatal("ordinary worker credential acquired an administrator relay ticket")
	}
	serviceTicket, err := service.DesktopAdministratorRelayTicket(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	viewerTicket, err := viewer.DesktopAdministratorRelayTicket(ctx, contract.DesktopRelayRequest{
		Reference: ref, Role: "viewer", LocalFingerprint: viewerPin, PeerFingerprint: servicePin,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.AttachDesktopRelay(ctx, viewerTicket); err == nil {
		t.Fatal("ordinary desktop relay accepted an administrator ticket")
	}
	viewerRelay, err := viewer.AttachDesktopAdministratorRelay(ctx, viewerTicket)
	if err != nil {
		t.Fatal(err)
	}
	defer viewerRelay.Close()
	serviceRelay, err := service.AttachDesktopAdministratorRelay(ctx, serviceTicket)
	if err != nil {
		t.Fatal(err)
	}
	defer serviceRelay.Close()

	opaque := []byte("opaque administrator input fixture")
	if err := viewerRelay.Write(ctx, opaque); err != nil {
		t.Fatal(err)
	}
	got, err := serviceRelay.Read(ctx)
	if err != nil || !bytes.Equal(got, opaque) {
		t.Fatalf("dedicated relay did not deliver the opaque payload: %v", err)
	}
	if delegated {
		apply(ordinaryGrants)
		if _, err := viewer.GrantDesktopAdministratorInput(ctx, envelope); err == nil {
			t.Fatal("revoked administrator input was renewed")
		}
		if _, err := serviceRelay.Read(ctx); err == nil {
			t.Fatal("revoked administrator relay stayed open")
		}
		apply(administratorGrants)
		if _, err := viewer.GrantDesktopAdministratorInput(ctx, envelope); err == nil {
			t.Fatal("restoring the policy revived an old local consent")
		}
	} else if err := serviceRelay.Close(); err != nil {
		t.Fatal(err)
	}
	view, err := viewer.DesktopStatus(ctx, contract.DesktopRead{Reference: ref})
	if err != nil || view.State != "running" {
		t.Fatalf("administrator relay closure changed the ordinary desktop: %+v, %v", view, err)
	}
}
