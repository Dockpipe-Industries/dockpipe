package remote

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func scopedReviewClient(t *testing.T, broker *Broker, endpoint string, host contract.ConnectionMember, node string) *Client {
	t.Helper()
	device := remoteidentityMustNew(t)
	client := remoteidentityMustNew(t)
	token, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	source := contract.ConnectionMember{Node: node, Fingerprint: remoteidentity.Fingerprint(device.PublicKey)}
	rule := contract.AccessRule{
		ClientKey: client.PublicKey, ClientTokenHash: Hash(token), Source: source,
		Destination: host,
		Grants:      []contract.AccessGrant{{Feature: "terminal.restricted", Scope: "limit", Roots: []string{"project"}}},
	}
	policy := contract.AccessPolicy{Name: "fixture", Rules: []contract.AccessRule{rule}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	broker.state.Nodes[source.Node] = Enrollment{TokenHash: Hash("fixture"), MachineKey: device.PublicKey}
	if broker.state.AccessPolicy == nil {
		broker.state.AccessPolicy = &policy
	} else {
		broker.state.AccessPolicy.Rules = append(broker.state.AccessPolicy.Rules, rule)
	}
	broker.mutex.Unlock()

	reviewer, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: endpoint, Token: token, MachineKey: client.PublicKey,
		MachinePrivateKey: client.PrivateKey, BrokerKey: broker.state.Identity.PublicKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reviewer.HTTP.CloseIdleConnections)

	var session ScopedSession
	if err := reviewer.Call(t.Context(), ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	reviewer.Token = session.Token
	return reviewer
}

func signFixtureReview(t *testing.T, key *ecdsa.PrivateKey, review BindingReview) *BindingProof {
	t.Helper()
	payload, err := review.BindingSigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(payload)
	signature, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return &BindingProof{PublicKey: publicKey, Signature: signature}
}
