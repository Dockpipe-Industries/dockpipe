package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/internal/testsupport/securitykey"
)

func networkUserChangeProof(t *testing.T, ctx context.Context, client *Client, key *securitykey.Fixture, path string, value any) contract.NetworkKeyAssertion {
	t.Helper()

	request, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var challenge contract.NetworkKeyChallenge
	change := contract.NetworkUserChange{Path: path, Request: request}
	if err := client.Call(ctx, contract.NetworkUserChangeBeginPath, change, &challenge); err != nil {
		t.Fatal(err)
	}

	return contract.NetworkKeyAssertion{ChallengeID: challenge.ID, Response: key.Assertion(challenge.Options)}
}

func changeNetworkUser(t *testing.T, ctx context.Context, client *Client, key *securitykey.Fixture, path string, value, output any) {
	t.Helper()

	proof := networkUserChangeProof(t, ctx, client, key, path, value)
	if err := client.Call(ctx, contract.NetworkUserChangeFinishPath, proof, output); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkUsersRequireOwnerAndPersistPerIssuer(t *testing.T) {
	root, broker, owner, _ := testBroker(t)
	ctx := context.Background()
	key := loadPairingHardware(t, broker)
	admin := contract.NetworkMembership{
		NetworkUserIdentity: contract.NetworkUserIdentity{Issuer: contract.HardwareKeyUserIssuer, Subject: "person-1"},
		Role:                contract.NetworkRoleAdmin,
	}
	member := contract.NetworkMembership{
		NetworkUserIdentity: contract.NetworkUserIdentity{Issuer: "https://identity.example.test", Subject: "person-1"},
		Role:                contract.NetworkRoleMember,
	}

	for _, path := range []string{contract.NetworkUsersPath, contract.NetworkUserChangeBeginPath, contract.NetworkUserChangeFinishPath} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		request.Header.Set("Authorization", "Bearer "+owner.Token)
		response := httptest.NewRecorder()
		broker.ServeHTTP(response, request)
		if response.Code != http.StatusLocked {
			t.Fatalf("%s accepted owner token without an OS-authenticated proof: %d", path, response.Code)
		}
	}

	if err := owner.Call(ctx, contract.NetworkUserSetPath, admin, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("owner changed membership without a fresh hardware assertion: %v", err)
	}

	for _, membership := range []contract.NetworkMembership{admin, member, admin} {
		var saved contract.NetworkMembership
		changeNetworkUser(t, ctx, owner, key, contract.NetworkUserSetPath, membership, &saved)
		if saved != membership {
			t.Fatalf("unexpected membership receipt: %+v", saved)
		}
	}

	var list []contract.NetworkMembership
	if err := owner.Call(ctx, contract.NetworkUsersPath, struct{}{}, &list); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(list, []contract.NetworkMembership{admin, member}) {
		t.Fatalf("issuer identities collided or exact retry duplicated a user: %+v", list)
	}

	invalid := admin
	invalid.Role = "owner"
	proof := networkUserChangeProof(t, ctx, owner, key, contract.NetworkUserSetPath, invalid)
	if err := owner.Call(ctx, contract.NetworkUserChangeFinishPath, proof, nil); err == nil {
		t.Fatal("set created an owner through the delegated membership registry")
	}
	changeNetworkUser(t, ctx, owner, key, contract.NetworkUserRemovePath, admin.NetworkUserIdentity, nil)

	reloaded, err := NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reloaded.state.NetworkUsers, []contract.NetworkMembership{member}) {
		t.Fatalf("unexpected memberships after reload: %+v", reloaded.state.NetworkUsers)
	}
}

func TestNamedAdminOnTwoClientsLosesAccessOnRevocation(t *testing.T) {
	root, broker, owner, _ := testBroker(t)
	ctx := context.Background()
	hardware := loadPairingHardware(t, broker)
	var fingerprints []string
	if err := owner.Call(ctx, contract.NetworkUserKeysPath, struct{}{}, &fingerprints); err != nil || len(fingerprints) != 1 {
		t.Fatalf("could not discover the owner's registered hardware key: %v", err)
	}
	admin := contract.NetworkMembership{
		NetworkUserIdentity:   contract.NetworkUserIdentity{Issuer: contract.HardwareKeyUserIssuer, Subject: "network-admin"},
		Role:                  contract.NetworkRoleAdmin,
		CredentialFingerprint: fingerprints[0],
	}
	changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserSetPath, admin, nil)

	makeKey := func() remoteidentity.Identity { return remoteidentityMustNew(t) }
	enrolled := func(name string) (contract.ConnectionMember, Enrollment) {
		identity := makeKey()
		token, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		return contract.ConnectionMember{Node: name, Fingerprint: remoteidentity.Fingerprint(identity.PublicKey)},
			Enrollment{MachineKey: identity.PublicKey, TokenHash: Hash(token)}
	}
	target, targetEnrollment := enrolled("shared-worker")
	firstSource, firstEnrollment := enrolled("first-machine")
	secondSource, secondEnrollment := enrolled("second-machine")
	broker.mutex.Lock()
	broker.state.Nodes[target.Node] = targetEnrollment
	broker.state.Nodes[firstSource.Node] = firstEnrollment
	broker.state.Nodes[secondSource.Node] = secondEnrollment
	brokerKey := broker.state.Identity.PublicKey
	broker.mutex.Unlock()

	var policy contract.AccessPolicy
	policy.Name = "two-client-test"
	makeClient := func(source contract.ConnectionMember) *Client {
		t.Helper()
		identity := makeKey()
		token, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		policy.Rules = append(policy.Rules, contract.AccessRule{
			Source: source, Destination: target, ClientKey: identity.PublicKey, ClientTokenHash: Hash(token),
			Grants: []contract.AccessGrant{{Feature: "monitoring.system"}},
		})
		client, err := NewWorkerClient(contract.WorkerConfig{
			Endpoint: owner.Endpoint, Token: token, MachineKey: identity.PublicKey,
			MachinePrivateKey: identity.PrivateKey, BrokerKey: brokerKey,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.HTTP.CloseIdleConnections)
		return client
	}
	firstEnrollmentClient := makeClient(firstSource)
	secondEnrollmentClient := makeClient(secondSource)
	var preview struct {
		Digest   string                 `json:"digest"`
		Previous *contract.AccessPolicy `json:"previous"`
		Policy   contract.AccessPolicy  `json:"policy"`
	}
	if err := owner.Call(ctx, "/v1/access-policy-preview", accessPolicyChange{Policy: policy}, &preview); err != nil {
		t.Fatal(err)
	}
	if err := owner.Call(ctx, "/v1/access-policy-apply", accessPolicyChange{Policy: policy, ExpectedDigest: preview.Digest}, nil); err != nil {
		t.Fatal(err)
	}

	for _, client := range []*Client{firstEnrollmentClient, secondEnrollmentClient} {
		binding := contract.NetworkUserBinding{NetworkUserIdentity: admin.NetworkUserIdentity, ClientKey: client.Identity.PublicKey}
		changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserBindPath, binding, nil)
		if err := client.Call(ctx, ScopedSignInPath, struct{}{}, nil); !errors.Is(err, ErrNamedSignInRequired) {
			t.Fatalf("enrollment alone signed in as a named admin: %v", err)
		}
	}

	for index := range policy.Rules {
		policy.Rules[index].User = &admin.NetworkUserIdentity
	}
	if err := owner.Call(ctx, "/v1/access-policy-preview", accessPolicyChange{Policy: policy}, &preview); err != nil {
		t.Fatal(err)
	}
	if err := owner.Call(ctx, "/v1/access-policy-apply", accessPolicyChange{Policy: policy, ExpectedDigest: preview.Digest}, nil); err != nil {
		t.Fatal(err)
	}
	wrong := policy
	wrong.Rules = slices.Clone(policy.Rules)
	wrong.Rules[0].User = &contract.NetworkUserIdentity{Issuer: contract.HardwareKeyUserIssuer, Subject: "another-user"}
	if err := owner.Call(ctx, "/v1/access-policy-preview", accessPolicyChange{Policy: wrong}, nil); err == nil {
		t.Fatal("a policy edit assigned the device to a different account without an account binding")
	}

	begin := func(client *Client) contract.NetworkKeyAssertion {
		t.Helper()
		var challenge contract.NetworkKeyChallenge
		if err := client.Call(ctx, ScopedSignInBeginPath, struct{}{}, &challenge); err != nil {
			t.Fatal(err)
		}
		if challenge.User == nil || *challenge.User != admin {
			t.Fatalf("unexpected account in sign-in review: %+v", challenge.User)
		}
		return contract.NetworkKeyAssertion{ChallengeID: challenge.ID, Response: hardware.Assertion(challenge.Options)}
	}
	signIn := func(enrollment *Client) *Client {
		t.Helper()
		var session ScopedSession
		proof := begin(enrollment)
		if err := enrollment.Call(ctx, ScopedSignInPath, proof, &session); err != nil {
			t.Fatal(err)
		}
		if session.User == nil || *session.User != admin || session.ExpiresAt.IsZero() {
			t.Fatalf("missing named admin session attributes: %+v", session.User)
		}
		if err := enrollment.Call(ctx, ScopedSignInPath, proof, nil); !errors.Is(err, errAccessDenied) {
			t.Fatalf("reused assertion was accepted: %v", err)
		}

		client := &Client{
			Endpoint: enrollment.Endpoint, Token: session.Token, Identity: enrollment.Identity,
			BrokerKey: enrollment.BrokerKey, HTTP: enrollment.HTTP,
		}
		return client
	}

	if err := secondEnrollmentClient.Call(ctx, ScopedSignInPath, begin(firstEnrollmentClient), nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("a sign-in proof could be transferred to another machine: %v", err)
	}

	var reviewed contract.NetworkKeyChallenge
	if err := firstEnrollmentClient.Call(ctx, ScopedSignInBeginPath, struct{}{}, &reviewed); err != nil {
		t.Fatal(err)
	}
	other := contract.NetworkMembership{
		NetworkUserIdentity: contract.NetworkUserIdentity{Issuer: "https://identity.example.test", Subject: "unrelated"},
		Role:                contract.NetworkRoleMember,
	}
	changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserSetPath, other, nil)
	changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserRemovePath, other.NetworkUserIdentity, nil)
	proof := contract.NetworkKeyAssertion{ChallengeID: reviewed.ID, Response: hardware.Assertion(reviewed.Options)}
	var session ScopedSession
	if err := firstEnrollmentClient.Call(ctx, ScopedSignInPath, proof, &session); err != nil || session.Token == "" {
		t.Fatalf("a different membership update invalidated the pending sign-in: %v", err)
	}

	first := signIn(firstEnrollmentClient)
	second := signIn(secondEnrollmentClient)
	if first.Token == second.Token {
		t.Fatal("two machines shared a session credential")
	}
	for _, client := range []*Client{first, second} {
		var nodes []contract.NodeStatus
		if err := client.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil || len(nodes) != 1 || nodes[0].Node != target.Node {
			t.Fatalf("named admin did not get its authorized inventory: %+v, %v", nodes, err)
		}
		if err := client.Call(ctx, contract.NetworkUserRemovePath, admin.NetworkUserIdentity, nil); !errors.Is(err, errAccessDenied) {
			t.Fatalf("named admin changed membership without a key: %v", err)
		}
		if err := client.Call(ctx, "/v1/access-policy-apply", accessPolicyChange{}, nil); !errors.Is(err, errAccessDenied) {
			t.Fatalf("named sign-in bypassed broker-owner policy control: %v", err)
		}
	}

	pending := begin(secondEnrollmentClient)
	changeNetworkUser(t, ctx, first, hardware, contract.NetworkUserRemovePath, admin.NetworkUserIdentity, nil)
	for _, client := range []*Client{first, second} {
		if err := client.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
			t.Fatal("a revoked named user kept an authenticated session")
		}
		if err := client.Call(ctx, "/v1/nodes", struct{}{}, nil); err == nil {
			t.Fatal("a revoked named user kept access to inventory")
		}
	}

	for _, client := range []*Client{firstEnrollmentClient, secondEnrollmentClient} {
		if err := client.Call(ctx, ScopedSignInBeginPath, struct{}{}, nil); !errors.Is(err, errAccessDenied) {
			t.Fatalf("revoked membership admitted a new login challenge: %v", err)
		}
		if err := client.Call(ctx, ScopedSignInPath, struct{}{}, nil); !errors.Is(err, ErrNamedSignInRequired) {
			t.Fatalf("revocation fell through to legacy scoped sign-in: %v", err)
		}
	}

	reloaded, err := NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.state.NetworkUsers) != 0 || len(reloaded.state.NetworkUserClients) != 2 {
		t.Fatal("revocation or fail-closed device bindings did not survive restart")
	}
	changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserSetPath, admin, nil)
	if err := secondEnrollmentClient.Call(ctx, ScopedSignInPath, pending, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("regrant resurrected a stale sign-in proof: %v", err)
	}
	if err := second.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("regrant resurrected a revoked session")
	}
	_ = signIn(secondEnrollmentClient)
}

func TestAccessPolicyRetiresNamedBindingsWithTheirLastRule(t *testing.T) {
	root, broker, owner, _ := testBroker(t)
	ctx := t.Context()
	source := remoteidentityMustNew(t)
	destination := remoteidentityMustNew(t)
	sourceMember := contract.ConnectionMember{Node: "source", Fingerprint: remoteidentity.Fingerprint(source.PublicKey)}
	destinationMember := contract.ConnectionMember{Node: "destination", Fingerprint: remoteidentity.Fingerprint(destination.PublicKey)}
	retained := remoteidentityMustNew(t)
	retired := remoteidentityMustNew(t)
	binding := contract.NetworkUserIdentity{Issuer: contract.HardwareKeyUserIssuer, Subject: "revoked"}
	rule := func(key string) contract.AccessRule {
		return contract.AccessRule{
			Source: sourceMember, Destination: destinationMember,
			ClientKey: key, ClientTokenHash: Hash(key),
			Grants: []contract.AccessGrant{{Feature: "monitoring.system"}},
		}
	}
	policy := &contract.AccessPolicy{Name: "network", Rules: []contract.AccessRule{rule(retained.PublicKey), rule(retired.PublicKey)}}

	broker.mutex.Lock()
	broker.state.Nodes[sourceMember.Node] = Enrollment{MachineKey: source.PublicKey, TokenHash: Hash(sourceMember.Node)}
	broker.state.Nodes[destinationMember.Node] = Enrollment{MachineKey: destination.PublicKey, TokenHash: Hash(destinationMember.Node)}
	broker.state.AccessPolicy = policy
	broker.state.NetworkUserClients = map[string]contract.NetworkUserIdentity{
		retained.PublicKey: binding,
		retired.PublicKey:  binding,
	}
	broker.mutex.Unlock()

	replacement := contract.AccessPolicy{Name: policy.Name, Rules: []contract.AccessRule{rule(retained.PublicKey)}}
	change := accessPolicyChange{Policy: replacement}
	var review struct {
		Digest   string                 `json:"digest"`
		Policy   contract.AccessPolicy  `json:"policy"`
		Previous *contract.AccessPolicy `json:"previous"`
	}
	if err := owner.Call(ctx, "/v1/access-policy-preview", change, &review); err != nil {
		t.Fatal(err)
	}
	change.ExpectedDigest = review.Digest
	if err := owner.Call(ctx, "/v1/access-policy-apply", change, nil); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.state.NetworkUserClients) != 1 || reloaded.state.NetworkUserClients[retained.PublicKey] != binding {
		t.Fatal("policy replacement did not persist retirement of the removed binding")
	}
	if _, allowed := reloaded.networkMembershipForClient(retained.PublicKey); allowed {
		t.Fatal("a revoked named user regained access while still enrolled")
	}
}

func TestNativeNetworkChallengesReplacePerEnrollmentAndReserveOwnerSlot(t *testing.T) {
	_, broker, _, _ := testBroker(t)
	loadPairingHardware(t, broker)
	broker.mutex.Lock()
	defer broker.mutex.Unlock()

	request := networkKeyChallenge{enrollment: "device"}
	first, err := broker.beginNetworkKeyChallenge(request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := broker.beginNetworkKeyChallenge(request)
	if err != nil || len(broker.networkKeyChallenges) != 1 || second.ID == first.ID {
		t.Fatalf("native retry did not replace the original challenge: %v", err)
	}
	if _, err := broker.consumeNetworkKeyChallenge(first.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("replaced challenge remained usable: %v", err)
	}

	for index := 1; index < maxNetworkKeyChallenges-1; index++ {
		_, err := broker.beginNetworkKeyChallenge(networkKeyChallenge{enrollment: strings.Repeat("x", index)})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := broker.beginNetworkKeyChallenge(networkKeyChallenge{enrollment: "additional"}); !errors.Is(err, errAccessDenied) {
		t.Fatalf("another scoped challenge used the reserved owner slot: %v", err)
	}
	if _, err := broker.beginNetworkKeyChallenge(networkKeyChallenge{}); err != nil {
		t.Fatalf("owner could not use its reserved slot: %v", err)
	}
	if _, err := broker.beginNetworkKeyChallenge(request); err != nil || len(broker.networkKeyChallenges) != maxNetworkKeyChallenges {
		t.Fatalf("replacing an existing scoped challenge at capacity should succeed: %v", err)
	}
}

func TestScopedEnrollmentCanRevokeOnlyItsExactSession(t *testing.T) {
	_, broker, owner, _ := testBroker(t)
	ctx := t.Context()
	destination := remoteidentityMustNew(t)
	dest := contract.ConnectionMember{Node: "worker", Fingerprint: remoteidentity.Fingerprint(destination.PublicKey)}
	policy := &contract.AccessPolicy{Name: "network"}
	enroll := func(node string) (*Client, contract.WorkerConfig) {
		t.Helper()
		source := remoteidentityMustNew(t)
		client := remoteidentityMustNew(t)
		token, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		sourceMember := contract.ConnectionMember{Node: node, Fingerprint: remoteidentity.Fingerprint(source.PublicKey)}
		config := contract.WorkerConfig{
			Endpoint: owner.Endpoint, Token: token, MachineKey: client.PublicKey, MachinePrivateKey: client.PrivateKey,
			BrokerKey: broker.state.Identity.PublicKey,
		}
		enrollment, err := NewWorkerClient(config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(enrollment.HTTP.CloseIdleConnections)

		broker.state.Nodes[node] = Enrollment{MachineKey: source.PublicKey, TokenHash: Hash(node)}
		policy.Rules = append(policy.Rules, contract.AccessRule{
			Source: sourceMember, Destination: dest, ClientKey: client.PublicKey,
			ClientTokenHash: Hash(token), Grants: []contract.AccessGrant{{Feature: "monitoring.system"}},
		})
		return enrollment, config
	}

	broker.mutex.Lock()
	broker.state.Nodes[dest.Node] = Enrollment{MachineKey: destination.PublicKey, TokenHash: Hash(dest.Node)}
	device, config := enroll("device")
	foreign, _ := enroll("foreign")
	broker.state.AccessPolicy = policy
	broker.mutex.Unlock()

	signIn := func() *Client {
		t.Helper()
		var session ScopedSession
		if err := device.Call(ctx, ScopedSignInPath, struct{}{}, &session); err != nil {
			t.Fatal(err)
		}
		signed := config
		signed.Token = session.Token
		client, err := NewWorkerClient(signed)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.HTTP.CloseIdleConnections)
		return client
	}

	first := signIn()
	revoke := ScopedSignOutRequest{SessionHash: Hash(first.Token)}
	if err := foreign.Call(ctx, ScopedSignOutPath, revoke, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("another enrollment revoked the session: %v", err)
	}
	if err := first.Call(ctx, ScopedStatusPath, struct{}{}, nil); err != nil {
		t.Fatalf("denied revoke changed the session: %v", err)
	}
	if err := device.Call(ctx, ScopedSignOutPath, revoke, nil); err != nil {
		t.Fatal(err)
	}
	if err := first.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("enrollment sign-out did not revoke its exact session")
	}

	next := signIn()
	if err := device.Call(ctx, ScopedSignOutPath, revoke, nil); err != nil {
		t.Fatalf("retry did not acknowledge the already absent session: %v", err)
	}
	if err := next.Call(ctx, ScopedStatusPath, struct{}{}, nil); err != nil {
		t.Fatalf("retry revoked the newer session: %v", err)
	}
	if err := next.Call(ctx, ScopedSignOutPath, struct{}{}, nil); err != nil {
		t.Fatalf("interactive sign-out was not preserved: %v", err)
	}
	if err := next.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("interactive sign-out did not revoke the session")
	}
}
