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
	if _, err := publishScopedSession(t.Context(), root, revision, session); err != nil {
		t.Fatal(err)
	}
	if _, err := lockScopedSession(root); err != nil {
		t.Fatal(err)
	}
	if _, err := publishScopedSession(t.Context(), root, revision, session); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("expected superseded sign-in to stay locked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, scopedSessionFilename)); !os.IsNotExist(err) {
		t.Fatalf("session remains on disk: %v", err)
	}

	revision, err = currentScopedRevision(root)
	if err != nil {
		t.Fatal(err)
	}
	session.Token = strings.Repeat("b", 64)
	if _, err := publishScopedSession(t.Context(), root, revision, session); err != nil {
		t.Fatalf("new sign-in cannot publish: %v", err)
	}
	if current, err := readCurrentScopedSession(root); err != nil || current.Token != session.Token {
		t.Fatalf("published session does not own the current revision: %v", err)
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
			if _, err := publishScopedSession(t.Context(), root, "", session); err != nil {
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

func TestScopedLockMigratesLegacyState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scoped")
	session := remoteio.ScopedSession{Token: strings.Repeat("a", 64)}
	statePath := filepath.Join(root, scopedRevisionFilename)
	sessionPath := filepath.Join(root, scopedSessionFilename)
	if err := remoteio.WritePrivate(statePath, strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
	if err := remoteio.WritePrivate(sessionPath, session); err != nil {
		t.Fatal(err)
	}
	if _, err := readCurrentScopedSession(root); err != nil {
		t.Fatalf("legacy signed-in session failed to load: %v", err)
	}

	pendingHash := remoteio.Hash(session.Token)
	if err := remoteio.WritePrivate(filepath.Join(root, scopedPendingSignOutFile), pendingHash); err != nil {
		t.Fatal(err)
	}
	if _, err := readCurrentScopedSession(root); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("legacy interrupted lock left the old file usable: %v", err)
	}
	if pending, err := lockScopedSession(root); err != nil || pending.hash != pendingHash || pending.token != "" {
		t.Fatalf("legacy pending revocation failed to migrate: %v", err)
	}
	state, err := readScopedLockState(root)
	if err != nil || state.legacy || state.PendingHash != pendingHash {
		t.Fatalf("legacy revocation did not move into the revision record: %v", err)
	}
}

func TestScopedLockRejectsSessionFileThatSurvivesRevisionChange(t *testing.T) {
	root := filepath.Join(t.TempDir(), "client")
	config := scopedSignInFixture(t, root, func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
		broker.ServeHTTP(w, r)
	})
	session := issueScopedFixtureSession(t, config)
	if _, err := publishScopedSession(t.Context(), root, "", session); err != nil {
		t.Fatal(err)
	}
	client, err := scopedOperatorClient(root)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()

	path := filepath.Join(root, scopedSessionFilename)
	var stale localScopedSession
	if err := remoteio.ReadPrivate(path, &stale); err != nil {
		t.Fatal(err)
	}
	if _, err := lockScopedSession(root); err != nil {
		t.Fatal(err)
	}
	state, err := readScopedLockState(root)
	if err != nil || state.Revision == stale.Revision || state.PendingHash == "" {
		t.Fatalf("lock did not advance the revision and record the session: %v", err)
	}
	// Exercise the revision comparison without the separate pending-hash guard.
	state.PendingHash = ""
	if err := writeScopedLockState(root, state); err != nil {
		t.Fatal(err)
	}
	// Simulate a stale local file surviving the completed lock.
	if err := remoteio.WritePrivate(path, stale); err != nil {
		t.Fatal(err)
	}
	if err := client.CheckScopedSession(); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("an existing client accepted the stale local file: %v", err)
	}
	if _, err := scopedOperatorClient(root); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("a new client accepted the stale local file: %v", err)
	}
}

func TestScopedLockRetriesUnpublishedSessionCompensation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "client")
	var requests atomic.Int32
	config := scopedSignInFixture(t, root, func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
		if r.URL.Path == remoteio.ScopedSignOutPath && requests.Add(1) == 1 {
			http.Error(w, "fixture transport unavailable", http.StatusServiceUnavailable)
			return
		}
		broker.ServeHTTP(w, r)
	})
	oldSession := issueScopedFixtureSession(t, config)
	if _, err := publishScopedSession(t.Context(), root, "", oldSession); err != nil {
		t.Fatal(err)
	}
	var oldFile localScopedSession
	path := filepath.Join(root, scopedSessionFilename)
	if err := remoteio.ReadPrivate(path, &oldFile); err != nil {
		t.Fatal(err)
	}
	newSession := issueScopedFixtureSession(t, config)
	if _, err := lockScopedSession(root); err != nil {
		t.Fatal(err)
	}
	if err := remoteio.WritePrivate(path, oldFile); err != nil {
		t.Fatal(err)
	}

	pending, err := publishScopedSession(t.Context(), root, "", newSession)
	pending.operator = &config
	if !errors.Is(err, remoteio.ErrOperatorLocked) || pending.hash != remoteio.Hash(newSession.Token) {
		t.Fatalf("sign-in did not stage compensation for the unpublished session: %v", err)
	}
	if err := finishScopedSignOut(t.Context(), root, pending); err == nil {
		t.Fatal("fixture compensation unexpectedly succeeded")
	}
	hash, err := readScopedSignOut(root)
	if err != nil || hash != pending.hash {
		t.Fatal("failed unpublished-session compensation lost its exact digest")
	}

	if err := runScopedSecurity(t.Context(), root, "lock"); err != nil {
		t.Fatalf("unpublished-session retry failed: %v", err)
	}
	client, err := config.client(newSession.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	if err := client.Call(t.Context(), remoteio.ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("unpublished session still has broker access after retry")
	}
	if hash, err := readScopedSignOut(root); err != nil || hash != "" || requests.Load() != 2 {
		t.Fatal("confirmed compensation retry did not clear its pending digest")
	}
}

func TestScopedLockPreservesAnUnreadableSessionForRetry(t *testing.T) {
	root := filepath.Join(t.TempDir(), "client")
	config := scopedSignInFixture(t, root, func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
		broker.ServeHTTP(w, r)
	})
	session := issueScopedFixtureSession(t, config)
	if _, err := publishScopedSession(t.Context(), root, "", session); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, scopedSessionFilename)
	var original localScopedSession
	if err := remoteio.ReadPrivate(path, &original); err != nil {
		t.Fatal(err)
	}
	if err := remoteio.WritePrivate(path, "fixture unreadable session"); err != nil {
		t.Fatal(err)
	}

	err := runScopedSecurity(t.Context(), root, "lock")
	if err == nil || !strings.Contains(err.Error(), scopedSignOutUnconfirmed) {
		t.Fatalf("unreadable session was not reported as an unconfirmed sign-out: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("unreadable session file was discarded: %v", err)
	}
	state, err := readScopedLockState(root)
	if err != nil || !state.RecoverSession || state.Revision == original.Revision {
		t.Fatalf("unreadable session did not commit a local lock: %v", err)
	}

	if err := remoteio.WritePrivate(path, original); err != nil {
		t.Fatal(err)
	}
	if _, err := scopedOperatorClient(root); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("a repaired session file regained local access: %v", err)
	}
	if err := runScopedSecurity(t.Context(), root, "lock"); err != nil {
		t.Fatalf("lock could not retry from the repaired local session: %v", err)
	}
	client, err := config.client(session.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	if err := client.Call(t.Context(), remoteio.ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("unreadable session remained usable at the broker after retry")
	}
}

func TestScopedClientInitRefreshesRegistrationAfterRePairing(t *testing.T) {
	t.Run("old broker confirms sign-out", func(t *testing.T) {
		checkScopedClientRePairing(t, false)
	})
	t.Run("old broker cannot confirm sign-out", func(t *testing.T) {
		checkScopedClientRePairing(t, true)
	})
}

func checkScopedClientRePairing(t *testing.T, failSignOut bool) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "client")
	brokerHandler := func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
		if failSignOut && r.URL.Path == remoteio.ScopedSignOutPath {
			http.Error(w, "fixture transport unavailable", http.StatusServiceUnavailable)
			return
		}
		broker.ServeHTTP(w, r)
	}
	original := scopedSignInFixture(t, root, brokerHandler)
	configPath := filepath.Join(root, "scoped-operator.json")
	readConfig := func() scopedOperatorConfig {
		t.Helper()
		var config scopedOperatorConfig
		if err := remoteio.ReadPrivate(configPath, &config); err != nil {
			t.Fatal(err)
		}
		return config
	}
	if err := configureScopedOperator(root); err != nil {
		t.Fatal(err)
	}
	if current := readConfig(); current.Token != original.Token || current.Identity.PublicKey != original.Identity.PublicKey {
		t.Fatal("client-init replaced a current registration")
	}

	workerPath := filepath.Join(root, "worker.json")
	var worker contract.WorkerConfig
	if err := remoteio.ReadPrivate(workerPath, &worker); err != nil {
		t.Fatal(err)
	}
	worker.Endpoint += "/"
	if err := remoteio.WritePrivate(workerPath, worker); err != nil {
		t.Fatal(err)
	}
	if err := configureScopedOperator(root); err != nil {
		t.Fatal(err)
	}
	if current := readConfig(); current.Token != original.Token || current.Identity.PublicKey != original.Identity.PublicKey ||
		current.Endpoint != worker.Endpoint {
		t.Fatal("a pinned broker address change did not retain its existing scoped identity")
	}

	oldSession := issueScopedFixtureSession(t, original)
	if _, err := publishScopedSession(t.Context(), root, "", oldSession); err != nil {
		t.Fatal(err)
	}
	replacementRoot := filepath.Join(t.TempDir(), "replacement")
	replacement := scopedSignInFixture(t, replacementRoot, brokerHandler)
	if err := remoteio.ReadPrivate(filepath.Join(replacementRoot, "worker.json"), &worker); err != nil {
		t.Fatal(err)
	}
	if err := remoteio.WritePrivate(workerPath, worker); err != nil {
		t.Fatal(err)
	}
	if err := configureScopedOperator(root); err != nil {
		t.Fatal(err)
	}
	current := readConfig()
	if current.Token == original.Token || current.Identity.PublicKey == original.Identity.PublicKey ||
		current.BrokerKey != replacement.BrokerKey || current.Source != replacement.Source {
		t.Fatal("client-init did not create an independent registration for the current pairing")
	}
	if _, err := scopedOperatorClient(root); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("previous scoped session remained usable after re-pairing: %v", err)
	}

	client, err := original.client(oldSession.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	err = client.Call(t.Context(), remoteio.ScopedStatusPath, struct{}{}, nil)
	if failSignOut && err != nil {
		t.Fatalf("fixture should leave the previous broker session active after the outage: %v", err)
	}
	if !failSignOut && err == nil {
		t.Fatal("previous broker still accepted the old signed-in session")
	}
	if state, err := readScopedLockState(root); err != nil || state.PendingHash != "" || state.RecoverSession {
		t.Fatalf("replacement registration retained the previous broker's retry state: %v", err)
	}
}

func TestScopedSetupChecksTheSamePairingAsClientInit(t *testing.T) {
	root := filepath.Join(t.TempDir(), "client")
	scopedSignInFixture(t, root, func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
		broker.ServeHTTP(w, r)
	})
	if !canConfigureScoped(root) {
		t.Fatal("valid paired worker cannot register a scoped client")
	}
	workerPath := filepath.Join(root, "worker.json")
	var worker contract.WorkerConfig
	if err := remoteio.ReadPrivate(workerPath, &worker); err != nil {
		t.Fatal(err)
	}
	worker.MachineKey = "invalid"
	if err := remoteio.WritePrivate(workerPath, worker); err != nil {
		t.Fatal(err)
	}
	if canConfigureScoped(root) || configureScopedOperator(root) == nil {
		t.Fatal("malformed worker identity qualified for scoped setup")
	}
}

func TestScopedStatusRechecksExpiryAfterBrokerReply(t *testing.T) {
	root := filepath.Join(t.TempDir(), "client")
	var expiredBeforeReply atomic.Bool
	config := scopedSignInFixture(t, root, func(w http.ResponseWriter, r *http.Request, broker http.Handler) {
		if r.URL.Path == remoteio.ScopedStatusPath {
			path := filepath.Join(root, scopedSessionFilename)
			var expired localScopedSession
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
	if _, err := publishScopedSession(t.Context(), root, "", session); err != nil {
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
	worker := contract.WorkerConfig{
		Node: source.Node, MachineKey: sourceIdentity.PublicKey, BrokerKey: config.BrokerKey, Endpoint: config.Endpoint,
	}
	if err := remoteio.WritePrivate(filepath.Join(clientRoot, "worker.json"), worker); err != nil {
		t.Fatal(err)
	}
	return config
}

func readScopedSignOut(root string) (string, error) {
	state, err := readScopedLockState(root)
	return state.PendingHash, err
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
