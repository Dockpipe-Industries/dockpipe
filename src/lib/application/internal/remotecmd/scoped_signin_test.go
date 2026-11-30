package remotecmd

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestScopedLockSupersedesPendingPublication(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scoped")
	if err := remoteio.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	release, err := remoteio.LockScopedOperator(root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	revision, err := currentScopedRevision(root)
	if err != nil {
		t.Fatal(err)
	}
	session := remoteio.ScopedSession{Token: strings.Repeat("a", 64)}
	if err := publishScopedSession(root, revision, session); err != nil {
		t.Fatal(err)
	}
	if _, err := lockScopedSession(root); err != nil {
		t.Fatal(err)
	}
	if err := publishScopedSession(root, revision, session); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("expected superseded sign-in to stay locked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, scopedSessionFilename)); !os.IsNotExist(err) {
		t.Fatalf("session remains on disk: %v", err)
	}

	revision, err = currentScopedRevision(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishScopedSession(root, revision, session); err != nil {
		t.Fatalf("new sign-in cannot publish: %v", err)
	}
}

func TestScopedLockRetriesTheExactBrokerSession(t *testing.T) {
	for _, name := range []string{"current-session", "newer-session"} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "client")
			var signOutRequests atomic.Int32
			firstAuthorization := make(chan string, 1)
			config := scopedSignInFixture(t, root, func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
				if r.URL.Path == remoteio.ScopedSignOutPath && signOutRequests.Add(1) == 1 {
					firstAuthorization <- r.Header.Get("Authorization")
					http.Error(w, "fixture transport unavailable", http.StatusServiceUnavailable)
					return
				}
				broker.ServeHTTP(w, r)
			})
			session := issueScopedFixtureSession(t, config)
			if err := publishScopedSession(root, "", session); err != nil {
				t.Fatal(err)
			}

			err := runScopedSecurity(t.Context(), root, "lock")
			if err == nil || !strings.Contains(err.Error(), scopedSignOutUnconfirmed) {
				t.Fatalf("broker sign-out failure was not reported: %v", err)
			}
			select {
			case authorization := <-firstAuthorization:
				if authorization != "Bearer "+session.Token {
					t.Fatal("first sign-out did not authenticate as the exact removed session")
				}
			default:
				t.Fatal("lock did not send sign-out after the broker challenge")
			}
			if _, err := scopedOperatorClient(root); !errors.Is(err, remoteio.ErrOperatorLocked) {
				t.Fatalf("local scoped access remained unlocked: %v", err)
			}
			pending, err := readScopedSignOut(root)
			if err != nil || pending != remoteio.Hash(session.Token) {
				t.Fatal("lock did not preserve the exact session digest for retry")
			}

			client, err := config.client(session.Token)
			if err != nil {
				t.Fatal(err)
			}
			defer client.HTTP.CloseIdleConnections()
			if err := client.Call(t.Context(), remoteio.ScopedStatusPath, struct{}{}, nil); err != nil {
				t.Fatalf("the synthetic transport failure changed the broker session: %v", err)
			}
			if name == "newer-session" {
				client.Token = issueScopedFixtureSession(t, config).Token
			}

			if err := runScopedSecurity(t.Context(), root, "lock"); err != nil {
				t.Fatalf("sign-out retry failed: %v", err)
			}
			if pending, err := readScopedSignOut(root); err != nil || pending != "" || signOutRequests.Load() != 2 {
				t.Fatal("acknowledged sign-out retry did not clear the pending state")
			}
			err = client.Call(t.Context(), remoteio.ScopedStatusPath, struct{}{}, nil)
			if name == "current-session" && err == nil {
				t.Fatal("the exact broker session remained active after retry")
			}
			if name == "newer-session" && err != nil {
				t.Fatalf("retry revoked a newer session: %v", err)
			}
		})
	}
}

func TestScopedStatusRechecksExpiryAfterBrokerReply(t *testing.T) {
	root := filepath.Join(t.TempDir(), "client")
	var expiredBeforeReply atomic.Bool
	config := scopedSignInFixture(t, root, func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
		if r.URL.Path == remoteio.ScopedStatusPath {
			path := filepath.Join(root, scopedSessionFilename)
			var expired remoteio.ScopedSession
			if err := remoteio.ReadPrivate(path, &expired); err != nil {
				t.Errorf("read fixture session during broker request: %v", err)
			} else {
				expired.ExpiresAt = time.Now().Add(-time.Second)
				if err := remoteio.WritePrivate(path, expired); err != nil {
					t.Errorf("expire fixture session during broker request: %v", err)
				} else {
					expiredBeforeReply.Store(true)
				}
			}
		}
		broker.ServeHTTP(w, r)
	})
	session := issueScopedFixtureSession(t, config)
	session.ExpiresAt = time.Now().Add(time.Minute)
	if err := publishScopedSession(root, "", session); err != nil {
		t.Fatal(err)
	}

	status := scopedSecurityStatus(root, t.Context())
	if !expiredBeforeReply.Load() {
		t.Fatal("the broker status request did not cross the local session expiry")
	}
	if !status.Locked || !status.ExpiresAt.IsZero() {
		t.Fatal("status reported an expired local session as unlocked")
	}
}

func scopedSignInFixture(t *testing.T, clientRoot string, intercept func(http.ResponseWriter, *http.Request, http.Handler)) scopedOperatorConfig {
	t.Helper()
	newIdentity := func() remoteidentity.Identity {
		t.Helper()
		identity, err := remoteidentity.New()
		if err != nil {
			t.Fatal(err)
		}
		return identity
	}
	brokerIdentity, clientIdentity := newIdentity(), newIdentity()
	sourceIdentity, targetIdentity := newIdentity(), newIdentity()
	source := contract.ConnectionMember{Node: "workstation", Fingerprint: remoteidentity.Fingerprint(sourceIdentity.PublicKey)}
	target := contract.ConnectionMember{Node: "worker", Fingerprint: remoteidentity.Fingerprint(targetIdentity.PublicKey)}
	token, err := remoteio.Secret()
	if err != nil {
		t.Fatal(err)
	}
	state := remoteio.BrokerState{
		Schema: contract.Version, Identity: &brokerIdentity, AdminHash: remoteio.Hash("fixture-admin"),
		Nodes: map[string]remoteio.Enrollment{
			source.Node: {TokenHash: remoteio.Hash("fixture-source"), MachineKey: sourceIdentity.PublicKey},
			target.Node: {TokenHash: remoteio.Hash("fixture-target"), MachineKey: targetIdentity.PublicKey},
		},
		Jobs: map[string]contract.Job{},
		AccessPolicy: &contract.AccessPolicy{Name: "fixture", Rules: []contract.AccessRule{{
			Source: source, ClientKey: clientIdentity.PublicKey, ClientTokenHash: remoteio.Hash(token), Destination: target,
			Grants: []contract.AccessGrant{{Feature: "monitoring.system"}},
		}}},
	}
	brokerRoot := filepath.Join(t.TempDir(), "broker")
	if err := remoteio.WritePrivate(filepath.Join(brokerRoot, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	broker, err := remoteio.NewBroker(brokerRoot)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		intercept(w, r, broker)
	}))
	t.Cleanup(server.Close)

	config := scopedOperatorConfig{
		Source: source, Identity: clientIdentity, BrokerKey: brokerIdentity.PublicKey, Endpoint: server.URL, Token: token,
	}
	if err := remoteio.WritePrivate(filepath.Join(clientRoot, "scoped-operator.json"), config); err != nil {
		t.Fatal(err)
	}
	return config
}

func issueScopedFixtureSession(t *testing.T, config scopedOperatorConfig) remoteio.ScopedSession {
	t.Helper()
	client, err := config.client(config.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()

	var session remoteio.ScopedSession
	if err := client.Call(t.Context(), remoteio.ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	return session
}
