package network

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type sessionTestTransport func(*http.Request) (*http.Response, error)

func (transport sessionTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestEnvironmentsDiscardsReplyIfSessionExpiresInFlight(t *testing.T) {
	var session Session
	client, err := remote.NewClient("https://fixture.invalid", testSecret(t))
	if err != nil {
		t.Fatal(err)
	}
	session.client = client
	session.expiresAt = time.Now().Add(time.Hour)
	client.HTTP.Transport = sessionTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/group-list" {
			session.expiresAt = time.Now().Add(-time.Second)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("[]"))}, nil
	})

	environments, err := session.Environments(t.Context())
	if environments != nil || !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected session expiry, got %+v and %v", environments, err)
	}
}

func TestEnvironmentRefreshPreservesSessionOnUnavailableChallenge(t *testing.T) {
	identity := testIdentity(t)
	broker := testIdentity(t)
	client, err := remote.NewWorkerClient(contract.WorkerConfig{
		Endpoint: "https://fixture.invalid", Token: testSecret(t), MachineKey: identity.PublicKey,
		MachinePrivateKey: identity.PrivateKey, BrokerKey: broker.PublicKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.HTTP.Transport = sessionTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/v1/machine-challenge" {
			t.Fatalf("unexpected request without a challenge: %s", request.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	session := &Session{client: client}
	if _, err := session.Environments(t.Context()); err == nil || errors.Is(err, ErrSessionExpired) {
		t.Fatalf("a temporarily unavailable broker changed session admission: %v", err)
	}
}

func TestSignedSessionListsOnlyGrantedEnvironments(t *testing.T) {
	brokerIdentity := testIdentity(t)
	phoneIdentity := testIdentity(t)
	phoneToken := testSecret(t)
	nodes := map[string]remote.Enrollment{}
	member := func(name string) contract.ConnectionMember {
		identity := testIdentity(t)
		nodes[name] = remote.Enrollment{MachineKey: identity.PublicKey, TokenHash: remote.Hash(testSecret(t))}
		return contract.ConnectionMember{Node: name, Fingerprint: remoteidentity.Fingerprint(identity.PublicKey)}
	}
	source := member("test-phone-source")
	blue := member("test-blue")
	green := member("test-green")
	visible := member("test-visible")
	member("test-private")

	policy := contract.AccessPolicy{Name: "test"}
	for _, target := range []contract.ConnectionMember{blue, visible} {
		grants := []contract.AccessGrant{{Feature: "monitoring.system"}}
		if target == blue {
			grants = append(grants, contract.AccessGrant{Feature: "workflows.run", Bundles: []string{remote.Hash("unavailable fixture bundle")}})
		}
		policy.Rules = append(policy.Rules, contract.AccessRule{
			Source: source, Destination: target, ClientKey: phoneIdentity.PublicKey,
			ClientTokenHash: remote.Hash(phoneToken),
			Grants:          grants,
		})
	}

	root := filepath.Join(t.TempDir(), "broker")
	if err := remote.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	state := remote.BrokerState{
		Schema: contract.Version, Identity: &brokerIdentity, AdminHash: remote.Hash(testSecret(t)),
		Nodes: nodes, Jobs: map[string]contract.Job{}, AccessPolicy: &policy,
		Groups: map[string]contract.ConnectionGroup{
			"test-blue-green": {Name: "test-blue-green", Members: []contract.ConnectionMember{blue, green}},
		},
	}
	if err := remote.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}

	broker, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	var activeBroker atomic.Pointer[remote.Broker]
	activeBroker.Store(broker)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		activeBroker.Load().ServeHTTP(writer, request)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	server.StartTLS()
	defer server.Close()

	invite := Invitation{
		Schema: InvitationSchema, Endpoint: server.URL, Token: phoneToken,
		BrokerKey: brokerIdentity.PublicKey, Identity: phoneIdentity,
	}
	encode := func() []byte {
		t.Helper()
		value, err := json.Marshal(invite)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}

	ctx := context.Background()
	if _, _, err := signIn(ctx, server.URL, encode(), remote.NewWorkerClient); err == nil {
		t.Fatal("sign-in accepted an untrusted HTTPS certificate")
	}
	invite.TestCertificate = server.Certificate().Raw
	if _, _, err := Connect(ctx, encode()); err == nil {
		t.Fatal("the public pairing flow accepted a raw JSON invitation")
	}

	session, environments, err := signIn(ctx, server.URL, encode(), remote.NewWorkerClient)
	if err != nil {
		t.Fatal(err)
	}
	want := []Environment{
		{Name: "test-blue-green", Kind: "Group", Status: "Offline", Members: []EnvironmentMember{{Name: "test-blue", Fingerprint: blue.Fingerprint}}},
		{Name: "test-visible", Kind: "Machine", Status: "Paired", Fingerprint: visible.Fingerprint, Access: &contract.NodeAccess{MonitoringSystem: true}},
	}
	if !reflect.DeepEqual(environments, want) {
		t.Fatalf("got %+v, want %+v", environments, want)
	}
	environments, err = session.Environments(ctx)
	if err != nil || !reflect.DeepEqual(environments, want) {
		t.Fatalf("refresh: got %+v, error %v", environments, err)
	}

	if err := session.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Environments(ctx); err == nil {
		t.Fatal("revoked session retained access to the inventory")
	}

	invite.BrokerKey = testIdentity(t).PublicKey
	if _, _, err := signIn(ctx, server.URL, encode(), remote.NewWorkerClient); err == nil {
		t.Fatal("sign-in accepted an unexpected broker identity")
	}
	invite.BrokerKey = brokerIdentity.PublicKey
	saved := encode()
	defer clear(saved)
	resumed, _, err := Unlock(ctx, server.URL, saved)
	if err != nil {
		t.Fatal(err)
	}

	// Restart the broker with the same enrollment and grants but no sessions.
	restarted, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	activeBroker.Store(restarted)
	if _, err := resumed.Environments(ctx); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("restart did not return the saved network to unlock: %v", err)
	}
	resumed, _, err = Unlock(ctx, server.URL, saved)
	if err != nil {
		t.Fatalf("the saved enrollment did not recover after restart: %v", err)
	}

	// Reload the isolated broker with the device grants removed.
	state.AccessPolicy = &contract.AccessPolicy{Name: "removed-device"}
	if err := remote.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	revoked, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	activeBroker.Store(revoked)

	if _, err := resumed.Environments(ctx); err == nil {
		t.Fatal("the previously unlocked session still had access after revocation")
	}
	if session, _, err := Unlock(ctx, server.URL, saved); err == nil || session != nil {
		t.Fatal("an enrollment removed from the broker policy could still unlock")
	}
}

func TestInvitationRejectsUnsafeDestinations(t *testing.T) {
	for _, endpoint := range []string{
		"http://127.0.0.1:47831", "https://name:password@broker.invalid", "https://broker.invalid/some/path",
	} {
		t.Run(endpoint, func(t *testing.T) {
			invite, err := json.Marshal(Invitation{
				Schema: InvitationSchema, Endpoint: endpoint, Token: testSecret(t),
			})
			if err != nil {
				t.Fatal(err)
			}
			client := func(contract.WorkerConfig) (*remote.Client, error) {
				t.Fatal("invalid invitation attempted a network connection")
				return nil, nil
			}
			if _, _, err := signIn(context.Background(), "", invite, client); err == nil {
				t.Fatal("unsafe invitation was accepted")
			}
		})
	}
}

func testIdentity(t *testing.T) remoteidentity.Identity {
	t.Helper()
	identity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func testSecret(t *testing.T) string {
	t.Helper()
	token, err := remote.Secret()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestProductionSignInRejectsPreviewEnrollmentBeforeConnecting(t *testing.T) {
	origin := "https://preview.invalid"
	data, err := json.Marshal(Invitation{Schema: InvitationSchema, Endpoint: origin, Token: testSecret(t)})
	if err != nil {
		t.Fatal(err)
	}

	newClient := func(contract.WorkerConfig) (*remote.Client, error) {
		t.Fatal("production sign-in attempted to connect using a preview enrollment")
		return nil, nil
	}
	session, _, err := signInWithPolicy(t.Context(), origin, data, newClient, false)
	if session != nil || err == nil || !strings.Contains(err.Error(), "requires a mobile preview build") {
		t.Fatalf("production sign-in did not reject the preview enrollment: %v", err)
	}
}

func TestProductionRevocationRejectsPreviewEnrollment(t *testing.T) {
	origin := "https://preview.invalid"
	enrollment, err := json.Marshal(Invitation{Schema: InvitationSchema, Endpoint: origin, Token: testSecret(t)})
	if err != nil {
		t.Fatal(err)
	}

	identity := &UnconfirmedRevocationError{
		Origin: origin, EnrollmentFingerprint: fingerprintEnrollment(enrollment), SessionHash: testSecret(t),
	}
	capsule, err := encodePairingRevocation(enrollment, identity)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name  string
		data  []byte
		retry func(context.Context, string, []byte, string, string, bool) error
	}{
		{"saved enrollment", enrollment, RetryRevocationWithPolicy},
		{"protected capsule", capsule, RetryPairingRevocationWithPolicy},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.retry(t.Context(), origin, test.data, identity.EnrollmentFingerprint, identity.SessionHash, false)
			if err == nil || !strings.Contains(err.Error(), "test-network enrollment requires a mobile preview build") {
				t.Fatalf("production revocation did not reject preview enrollment before connecting: %v", err)
			}
		})
	}
}
