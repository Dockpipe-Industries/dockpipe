package network

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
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

	type rollbackAttempt struct {
		bearerHash  string
		sessionHash string
	}

	var failActivation atomic.Bool
	var capture sync.Mutex
	var issuedToken string
	var rollbacks []rollbackAttempt
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if failActivation.Load() {
			switch request.URL.Path {
			case remote.ScopedSignInPath:
				response := httptest.NewRecorder()
				active.Load().ServeHTTP(response, request)
				var issued remote.ScopedSession
				if response.Code == http.StatusOK && remote.Decode(response.Body.Bytes(), &issued) == nil {
					capture.Lock()
					issuedToken = issued.Token
					capture.Unlock()
				}
				for key, values := range response.Header() {
					writer.Header()[key] = values
				}
				writer.WriteHeader(response.Code)
				_, _ = writer.Write(response.Body.Bytes())
				return
			case remote.ScopedSignOutPath:
				var rollback remote.ScopedSignOutRequest
				if err := json.NewDecoder(request.Body).Decode(&rollback); err != nil {
					http.Error(writer, "fixture received an invalid rollback request", http.StatusBadRequest)
					return
				}
				bearer, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
				capture.Lock()
				rollbacks = append(rollbacks, rollbackAttempt{
					bearerHash:  remote.Hash(bearer),
					sessionHash: rollback.SessionHash,
				})
				capture.Unlock()
				http.Error(writer, "fixture rejected revocation", http.StatusServiceUnavailable)
				return
			case "/v1/nodes":
				http.Error(writer, "fixture rejected environment discovery", http.StatusServiceUnavailable)
				return
			}
		}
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
	if session, _, _, recovery, err := enrollment.activate(ctx, newScopedClient); session != nil || len(recovery) != 0 || err == nil {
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

	failActivation.Store(true)
	session, visible, saved, capsule, err := enrollment.activate(ctx, newScopedClient)
	failActivation.Store(false)
	defer clear(capsule)

	var pendingRevocation *UnconfirmedRevocationError
	capture.Lock()
	failedToken := issuedToken
	failedRollbacks := append([]rollbackAttempt(nil), rollbacks...)
	capture.Unlock()
	if session != nil || len(visible) != 0 || len(saved) != 0 || !errors.As(err, &pendingRevocation) {
		t.Fatalf("activation did not preserve an unconfirmed rollback: %v", err)
	}
	if !secret(failedToken) {
		t.Fatal("fixture did not capture the session issued during failed activation")
	}
	expectedSessionHash := remote.Hash(failedToken)
	if len(failedRollbacks) != 2 ||
		failedRollbacks[0].bearerHash != expectedSessionHash || failedRollbacks[0].sessionHash != "" ||
		failedRollbacks[1].sessionHash != expectedSessionHash {
		t.Fatal("both rollback attempts must target the session issued during failed activation")
	}

	var recovery pairingRevocation
	if err := remote.Decode(capsule, &recovery); err != nil {
		t.Fatal(err)
	}
	defer clear(recovery.Enrollment)
	if recovery.Origin != pendingRevocation.Origin || recovery.SessionHash != pendingRevocation.SessionHash ||
		recovery.SessionHash != expectedSessionHash ||
		recovery.EnrollmentFingerprint != pendingRevocation.EnrollmentFingerprint ||
		fingerprintEnrollment(recovery.Enrollment) != pendingRevocation.EnrollmentFingerprint {
		t.Fatal("activation recovery did not bind the exact issued session and enrollment")
	}

	retryClient, _, err := enrollmentClient(recovery.Origin, recovery.Enrollment, newScopedClient, false)
	if err != nil {
		t.Fatal(err)
	}
	if failedRollbacks[1].bearerHash != remote.Hash(retryClient.Token) {
		t.Fatal("rollback fallback did not use the enrollment credential")
	}
	sessionProbe, _, err := enrollmentClient(recovery.Origin, recovery.Enrollment, newScopedClient, false)
	if err != nil {
		t.Fatal(err)
	}
	sessionProbe.Token = failedToken
	if err := sessionProbe.Call(ctx, remote.ScopedStatusPath, struct{}{}, nil); err != nil {
		t.Fatalf("the issued session was unavailable before recovery: %v", err)
	}
	if err := revokeEnrollmentSession(ctx, retryClient, recovery.SessionHash); err != nil {
		t.Fatalf("the preserved enrollment could not revoke the exact session: %v", err)
	}
	if err := sessionProbe.Call(ctx, remote.ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("the issued session remained active after recovery")
	}

	session, visible, saved, capsule, err = enrollment.activate(ctx, newScopedClient)
	if err != nil || len(capsule) != 0 {
		clear(capsule)
		t.Fatalf("successful activation returned an error or recovery data: %v", err)
	}
	defer clear(saved)
	if len(visible) != 1 || visible[0].Name != "linux" || session.CanTestHostApproval() {
		t.Fatal("the phone did not get precisely the scoped network access")
	}
	replacement, _, freshEnrollment, freshRecovery, err := enrollment.activate(ctx, newScopedClient)
	defer clear(freshEnrollment)
	defer clear(freshRecovery)
	if err != nil {
		t.Fatalf("could not resume the same pending device identity: %v", err)
	}
	if _, err := session.Environments(ctx); err == nil {
		t.Fatal("a resumed activation left the earlier scoped session active")
	}
	if err := replacement.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := signIn(ctx, server.URL, saved, newScopedClient); err != nil {
		t.Fatalf("could not resume from the scoped enrollment after sign-out: %v", err)
	}
}
