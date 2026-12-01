package remote

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestHardwarePairingCommitsReviewedPhoneAccess(t *testing.T) {
	root, broker, owner, server := testBroker(t)
	fixture := loadPairingHardware(t, broker)
	ctx := context.Background()

	desktopToken, _ := Secret()
	desktop := remoteidentityMustNew(t)
	broker.state.Nodes["desktop"] = Enrollment{TokenHash: Hash(desktopToken), MachineKey: desktop.PublicKey}
	otherToken, _ := Secret()
	other := remoteidentityMustNew(t)
	broker.state.Nodes["other-desktop"] = Enrollment{TokenHash: Hash(otherToken), MachineKey: other.PublicKey}

	phoneToken, _ := Secret()
	clientToken, _ := Secret()
	request, phone := signedTestPairing(t, "phone", phoneToken)
	client := remoteidentityMustNew(t)
	request.Client = &contract.PairingClient{Key: client.PublicKey, TokenHash: Hash(clientToken)}
	if err := SignPairingRequest(&request, phone); err != nil {
		t.Fatal(err)
	}
	if err := SignPairingClient(&request, client); err != nil {
		t.Fatal(err)
	}

	// A phone paired by the old flow can request its initial grants with its
	// existing device identity.
	broker.state.Nodes[request.Node] = Enrollment{TokenHash: Hash(phoneToken), MachineKey: phone.PublicKey}
	if err := broker.save(); err != nil {
		t.Fatal(err)
	}
	if err := owner.Call(ctx, "/v1/pairing-open", nil, nil); err != nil {
		t.Fatal(err)
	}
	public, err := NewClient(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	defer public.HTTP.CloseIdleConnections()

	substituted := request
	substituted.ClientProof = ""
	if err := public.Call(ctx, "/v1/pairing-request", substituted, nil); err == nil {
		t.Fatal("accepted registration without scoped client proof")
	}

	var status contract.PairingStatus
	if err := public.Call(ctx, "/v1/pairing-request", request, &status); err != nil {
		t.Fatal(err)
	}
	if status.Status != "pending" || status.Client == nil || *status.Client != *request.Client {
		t.Fatal("the owner cannot review the phone’s signed registration")
	}

	nonce, _ := Secret()
	begin := contract.PairingChallengeRequest{Code: status.Code, Nonce: nonce}
	var challenge contract.PairingChallenge
	if err := owner.Call(ctx, "/v1/approve-begin", begin, &challenge); err == nil {
		t.Fatal("scoped pairing skipped the access review")
	}

	destination := contract.ConnectionMember{Node: "desktop", Fingerprint: remoteidentity.Fingerprint(desktop.PublicKey)}
	begin.Grants = []contract.PairingGrant{{
		Destination: destination, Grants: []contract.AccessGrant{{Feature: "monitoring.system"}},
	}}
	// A single selected workflow grant may contain 32 exact bundle digests.
	bundles := make([]string, 32)
	for index := range bundles {
		bundles[index] = Hash(fmt.Sprint(index))
	}
	bulk := begin
	bulk.Grants = []contract.PairingGrant{
		{Destination: destination, Grants: []contract.AccessGrant{{Feature: "workflows.run", Bundles: bundles}}},
		{Destination: contract.ConnectionMember{Node: "other-desktop", Fingerprint: remoteidentity.Fingerprint(other.PublicKey)},
			Grants: []contract.AccessGrant{{Feature: "monitoring.system"}}},
	}
	var bulkChallenge contract.PairingChallenge
	if err := owner.Call(ctx, "/v1/approve-begin", bulk, &bulkChallenge); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPairingChallenge(bulkChallenge, broker.state.Identity.PublicKey, status.Code, nonce); err != nil {
		t.Fatal(err)
	}

	large := begin
	large.Grants = largePairingGrantSelection(t, broker)
	raw := marshal(t, large)
	if len(raw) <= remoteidentity.MaxSignedPayload || len(raw) > contract.MaxPairingGrantsBody {
		t.Fatalf("fixture must exceed the former signing limit but fit the route limit, got %d bytes", len(raw))
	}
	var largeChallenge contract.PairingChallenge
	if err := owner.Call(ctx, "/v1/approve-begin", large, &largeChallenge); err != nil {
		t.Fatalf("large valid grant selection could not be reviewed: %v", err)
	}
	if err := VerifyPairingChallenge(largeChallenge, broker.state.Identity.PublicKey, status.Code, nonce); err != nil {
		t.Fatal(err)
	}
	changedLarge := largeChallenge
	changedLarge.Grants = slices.Clone(largeChallenge.Grants)
	changedLarge.Grants[0].Destination.Node = "host-new"
	if err := VerifyPairingChallenge(changedLarge, broker.state.Identity.PublicKey, status.Code, nonce); err == nil {
		t.Fatal("the signed large selection accepted different grants")
	}

	if err := owner.Call(ctx, "/v1/approve-begin", begin, &challenge); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPairingChallenge(challenge, broker.state.Identity.PublicKey, status.Code, nonce); err != nil {
		t.Fatal(err)
	}
	changed := challenge
	changed.Grants = []contract.PairingGrant{{
		Destination: destination, Grants: []contract.AccessGrant{{Feature: "terminal.host", Roots: []string{"home"}}},
	}}
	if err := VerifyPairingChallenge(changed, broker.state.Identity.PublicKey, status.Code, nonce); err == nil {
		t.Fatal("the signed confirmation accepted a different permission")
	}

	// An access change during the hardware-key prompt requires a new review.
	broker.mutex.Lock()
	broker.state.AccessPolicy = &contract.AccessPolicy{Name: "updated-network"}
	broker.mutex.Unlock()
	stale := contract.PairingApproval{Code: status.Code, ChallengeID: challenge.ID, Response: fixture.Assertion(challenge.Options)}
	if err := owner.Call(ctx, "/v1/approve", stale, nil); err == nil {
		t.Fatal("the broker accepted authorization under a stale access policy")
	}
	begin.Nonce, _ = Secret()
	if err := owner.Call(ctx, "/v1/approve-begin", begin, &challenge); err != nil {
		t.Fatal(err)
	}

	approval := contract.PairingApproval{Code: status.Code, ChallengeID: challenge.ID, Response: fixture.Assertion(challenge.Options)}
	if err := owner.Call(ctx, "/v1/approve", approval, nil); err != nil {
		t.Fatal(err)
	}

	reopened, err := NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	rules := reopened.state.AccessPolicy.Rules
	if reopened.state.Pairings[status.Code].Status != "approved" || len(rules) != 1 ||
		reopened.state.AccessPolicy.Name != "updated-network" {
		t.Fatal("the pairing and its grant were not stored together")
	}
	rule := rules[0]
	if rule.ClientKey != client.PublicKey || rule.ClientTokenHash != Hash(clientToken) ||
		rule.Destination != destination || len(rule.Grants) != 1 || rule.Grants[0].Feature != "monitoring.system" {
		t.Fatal("the broker installed a different grant")
	}

	scoped, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: server.URL, Token: clientToken, MachineKey: client.PublicKey,
		MachinePrivateKey: client.PrivateKey, BrokerKey: broker.state.Identity.PublicKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer scoped.HTTP.CloseIdleConnections()
	var session ScopedSession
	if err := scoped.Call(ctx, ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	scoped.Token = session.Token
	var nodes []contract.NodeStatus
	if err := scoped.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Node != "desktop" || nodes[0].Access == nil || !nodes[0].Access.MonitoringSystem {
		t.Fatal("the phone did not receive exactly the reviewed machine access")
	}
	if nodes[0].Access.DesktopView || nodes[0].Access.Browser || nodes[0].Access.MonitoringContainers {
		t.Fatal("the phone received a feature the owner did not select")
	}

	if err := owner.Call(ctx, "/v1/revoke", map[string]string{"id": request.Node}, nil); err != nil {
		t.Fatal(err)
	}
	newToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	workerOnly := contract.PairingRequest{Node: request.Node, Token: newToken}
	if err := SignPairingRequest(&workerOnly, phone); err != nil {
		t.Fatal(err)
	}
	if err := public.Call(ctx, "/v1/pairing-request", workerOnly, &status); err != nil {
		t.Fatal(err)
	}
	begin = contract.PairingChallengeRequest{Code: status.Code, Nonce: nonce}
	if err := owner.Call(ctx, "/v1/approve-begin", begin, &challenge); err != nil {
		t.Fatal(err)
	}
	approval = contract.PairingApproval{Code: status.Code, ChallengeID: challenge.ID, Response: fixture.Assertion(challenge.Options)}
	if err := owner.Call(ctx, "/v1/approve", approval, nil); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	_, retained := broker.scopedClient(clientToken)
	reenrolled := broker.state.Nodes[request.Node]
	broker.mutex.Unlock()
	if retained || reenrolled.Revoked || reenrolled.TokenHash != Hash(newToken) {
		t.Fatal("new worker enrollment retained the previous scoped grant")
	}

	scoped.Token = clientToken
	if err := scoped.Call(ctx, ScopedSignInPath, struct{}{}, nil); err == nil {
		t.Fatalf("the worker-only reapproval restored the previous scoped token: %v", err)
	}
}

func largePairingGrantSelection(t *testing.T, broker *Broker) []contract.PairingGrant {
	t.Helper()

	var roots, addresses []string
	for index := range 32 {
		roots = append(roots, fmt.Sprintf("%s%02d", strings.Repeat("r", 62), index))
		label := strings.Repeat("a", 60)
		addresses = append(addresses, fmt.Sprintf("%s.%s.%s.%s%02d:443", label, label, label, label, index))
	}
	grants := []contract.AccessGrant{{Feature: "browser.connect", Addresses: addresses}}
	for _, feature := range []string{"files.read", "files.write", "git.read", "git.write", "git.publish", "terminal.restricted"} {
		grants = append(grants, contract.AccessGrant{Feature: feature, Roots: roots})
	}

	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	var selections []contract.PairingGrant
	for index := range 60 {
		node := fmt.Sprintf("host-%02d", index)
		identity := remoteidentityMustNew(t)
		broker.state.Nodes[node] = Enrollment{MachineKey: identity.PublicKey, TokenHash: Hash(node)}
		selections = append(selections, contract.PairingGrant{
			Destination: contract.ConnectionMember{Node: node, Fingerprint: remoteidentity.Fingerprint(identity.PublicKey)},
			Grants:      grants,
		})
	}
	return selections
}

func TestPendingPairingUsesTheReviewedEnrollment(t *testing.T) {
	_, broker, _, _ := testBroker(t)
	identity := remoteidentityMustNew(t)
	expiry := time.Now().Add(time.Minute)
	broker.state.PairingUntil = expiry
	session := PairingSession{ExistingEnrollment: true, TokenHash: Hash("enrolled token"), MachineKey: identity.PublicKey,
		PairingStatus: contract.PairingStatus{Code: "pending", Node: "paired", Status: "pending", ExpiresAt: expiry, Client: &contract.PairingClient{}},
	}
	broker.state.Pairings[session.Code] = session
	broker.state.Nodes[session.Node] = Enrollment{TokenHash: session.TokenHash, MachineKey: session.MachineKey}
	if _, err := broker.pendingPairing(session.Code); err != nil {
		t.Fatal(err)
	}

	revoked := broker.state.Nodes[session.Node]
	revoked.Revoked = true
	broker.state.Nodes[session.Node] = revoked
	if _, err := broker.pendingPairing(session.Code); err == nil {
		t.Fatal("revoked enrollment is still pending")
	}

	session.ExistingEnrollment = false
	session.TokenHash = Hash("newly reviewed credential")
	broker.state.Pairings[session.Code] = session
	if _, err := broker.pendingPairing(session.Code); err != nil {
		t.Fatalf("independently reviewed enrollment cannot proceed: %v", err)
	}
}
