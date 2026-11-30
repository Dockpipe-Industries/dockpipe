package remote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func recordedWorkerCall(t *testing.T, broker *Broker, token, path, nonce, signature string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "http://broker.example"+path, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set(machineNonceHeader, nonce)
	request.Header.Set(machineSignatureHeader, signature)
	recorder := httptest.NewRecorder()
	broker.ServeHTTP(recorder, request)
	return recorder
}

func testMachineNonce(t *testing.T, broker *Broker, token string) string {
	t.Helper()
	requestNonce, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(machineChallengeRequest{Nonce: requestNonce})
	if err != nil {
		t.Fatal(err)
	}
	response := recordedWorkerCall(t, broker, token, "/v1/machine-challenge", "", "", payload)
	if response.Code != http.StatusOK {
		t.Fatalf("challenge failed: %d", response.Code)
	}
	var challenge machineChallengeResponse
	if err := json.Unmarshal(response.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	return challenge.Nonce
}

func TestMachineProofRejectsReplayExpiryAndScopeChanges(t *testing.T) {
	for _, scenario := range []string{"replay", "expired", "different-path", "different-body", "different-node", "after-restart"} {
		t.Run(scenario, func(t *testing.T) {
			root, broker, _, _ := testBroker(t)
			identity := remoteidentityMustNew(t)
			token, _ := Secret()
			otherToken, _ := Secret()
			broker.state.Nodes["worker"] = Enrollment{TokenHash: Hash(token), MachineKey: identity.PublicKey}
			broker.state.Nodes["other"] = Enrollment{TokenHash: Hash(otherToken), MachineKey: identity.PublicKey}
			if err := broker.save(); err != nil {
				t.Fatal(err)
			}
			nonce := testMachineNonce(t, broker, token)
			body := []byte(`{"session":"` + strings.Repeat("a", 64) + `"}`)
			path := "/v1/next"
			signature, err := identity.Sign(machineMessage("request", nonce, path, 0, body))
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "replay":
				if response := recordedWorkerCall(t, broker, token, path, nonce, signature, body); response.Code != http.StatusOK {
					t.Fatal("valid request rejected")
				}
			case "expired":
				broker.machineChallenges[nonce] = machineChallenge{Node: "worker", ExpiresAt: time.Now().Add(-time.Second)}
			case "different-path":
				path = "/v1/result"
			case "different-body":
				body = []byte(`{}`)
			case "different-node":
				token = otherToken
			case "after-restart":
				broker, err = NewBroker(root)
				if err != nil {
					t.Fatal(err)
				}
			}
			if response := recordedWorkerCall(t, broker, token, path, nonce, signature, body); response.Code != http.StatusUnauthorized {
				t.Fatalf("invalid machine request accepted: %d", response.Code)
			}
		})
	}
}

func TestMachineChallengeCapacityIsPerNode(t *testing.T) {
	_, broker, _, _ := testBroker(t)
	identity := remoteidentityMustNew(t)
	attacker, _ := Secret()
	healthy, _ := Secret()
	broker.state.Nodes["attacker"] = Enrollment{TokenHash: Hash(attacker), MachineKey: identity.PublicKey}
	broker.state.Nodes["healthy"] = Enrollment{TokenHash: Hash(healthy), MachineKey: identity.PublicKey}
	for i := 0; i < 140; i++ {
		_ = testMachineNonce(t, broker, attacker)
	}
	if len(broker.machineChallenges) != 4 {
		t.Fatalf("one node retained %d nonces", len(broker.machineChallenges))
	}
	_ = testMachineNonce(t, broker, healthy)
	if len(broker.machineChallenges) != 5 {
		t.Fatal("one machine starved another machine's challenge capacity")
	}
}

func TestMachineChallengeBudgetsSeparateScopedAndWorkerTraffic(t *testing.T) {
	_, broker, _, _ := testBroker(t)
	machine := remoteidentityMustNew(t)
	workerToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	enrollmentToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	scopedIdentity := remoteidentityMustNew(t)
	fingerprint := remoteidentity.Fingerprint(machine.PublicKey)
	broker.state.Nodes["worker"] = Enrollment{MachineKey: machine.PublicKey, TokenHash: Hash(workerToken)}
	broker.state.Nodes["source"] = Enrollment{MachineKey: machine.PublicKey, TokenHash: Hash("source token")}
	rule := contract.AccessRule{
		Source:          contract.ConnectionMember{Node: "source", Fingerprint: fingerprint},
		Destination:     contract.ConnectionMember{Node: "worker", Fingerprint: fingerprint},
		ClientKey:       scopedIdentity.PublicKey,
		ClientTokenHash: Hash(enrollmentToken),
		Grants:          []contract.AccessGrant{{Feature: "monitoring.system"}},
	}
	broker.state.AccessPolicy = &contract.AccessPolicy{Name: "network", Rules: []contract.AccessRule{rule}}

	for range machineChallengesPerIdentity + 1 {
		_ = testMachineNonce(t, broker, enrollmentToken)
	}
	if len(broker.scopedMachineChallenges) != machineChallengesPerIdentity || len(broker.machineChallenges) != 0 {
		t.Fatal("scoped enrollment challenges did not respect their per-identity budget")
	}

	expires := time.Now().Add(time.Minute)
	for index := len(broker.scopedMachineChallenges); index < maxScopedMachineChallenges; index++ {
		identity := fmt.Sprintf("scoped:fixture-%d", index)
		broker.scopedMachineChallenges[Hash(identity)] = machineChallenge{Node: identity, ExpiresAt: expires}
	}
	_ = testMachineNonce(t, broker, workerToken)
	if len(broker.scopedMachineChallenges) != maxScopedMachineChallenges || len(broker.machineChallenges) != 1 {
		t.Fatal("a full scoped budget blocked worker issuance")
	}

	session, err := broker.issueScopedSession(rule, contract.NetworkMembership{})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(machineChallengeRequest{Nonce: Hash("test nonce")})
	if err != nil {
		t.Fatal(err)
	}
	response := recordedWorkerCall(t, broker, session.Token, "/v1/machine-challenge", "", "", body)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("a new scoped identity exceeded its budget: HTTP %d", response.Code)
	}

	for index := len(broker.machineChallenges); index < maxWorkerMachineChallenges; index++ {
		identity := fmt.Sprintf("fixture-worker-%d", index)
		broker.machineChallenges[Hash(identity)] = machineChallenge{Node: identity, ExpiresAt: expires}
	}
	_ = testMachineNonce(t, broker, enrollmentToken)
	if len(broker.scopedMachineChallenges) != maxScopedMachineChallenges || len(broker.machineChallenges) != maxWorkerMachineChallenges {
		t.Fatal("a full worker budget prevented a scoped challenge replacement")
	}
}
