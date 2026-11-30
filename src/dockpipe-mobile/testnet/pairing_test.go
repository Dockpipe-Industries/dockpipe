package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

func TestPairingQRChecksTheBrokerAndCanBeRedeemedOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	scratch := filepath.Join(t.TempDir(), "network")
	if err := remote.PrivateDirectory(scratch); err != nil {
		t.Fatal(err)
	}

	broker, invitation, err := createFixture(scratch, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	invitation.TestCertificate = server.Certificate().Raw
	invitation.HostApprovalTest = true
	invitation.HostApprovalPlatform = "darwin"

	var executions atomic.Int64
	var firstExecution atomic.Pointer[approvalProof]
	approval, err := newPreviewApproval(invitation, "darwin", "test-policy",
		func(_ context.Context, proof approvalProof) error {
			executions.Add(1)
			firstExecution.CompareAndSwap(nil, &proof)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	broker.SetMobileApprovalHandler(approval.handle)

	handler, err := qrPairing(scratch, invitation, inventoryOnly(broker))
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", handler)

	data, err := os.ReadFile(filepath.Join(scratch, pairingName))
	if err != nil {
		t.Fatal(err)
	}

	qr, err := url.Parse(string(data))
	if err != nil {
		t.Fatal(err)
	}
	code := qr.Query().Get("code")
	request := func(candidate string) int {
		t.Helper()

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+network.PairingPath, strings.NewReader(candidate))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "text/plain")

		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)

		return response.StatusCode
	}

	if status := request(strings.Repeat("0", len(code))); status != http.StatusForbidden {
		t.Fatalf("wrong pairing code returned %d", status)
	}

	wrongPin := network.PairingQR(server.URL, code, []byte("different certificate"))
	if session, _, err := network.Connect(ctx, []byte(wrongPin)); err == nil || session != nil {
		t.Fatal("sign-in accepted the wrong certificate pin")
	}

	rootSlash := network.PairingQR(server.URL+"/", code, server.Certificate().Raw)
	session, environments, enrollment, err := network.Pair(ctx, []byte(rootSlash))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(enrollment)

	if !session.CanTestHostApproval() || session.HostApprovalPlatform() != "darwin" || len(environments) != 2 {
		t.Fatalf("unexpected scoped session: host=%q, environments=%d", session.HostApprovalPlatform(), len(environments))
	}

	runs, err := session.RecentWorkflowRuns(ctx)
	if err != nil || len(runs) != 1 || runs[0].ID != "preview-workflow" || runs[0].Machine != "test-blue" {
		t.Fatalf("unexpected scoped workflow runs: %+v, %v", runs, err)
	}

	phone, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	phoneKey, err := phone.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}

	challenge, err := session.BeginHostApproval(ctx, phoneKey)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := challenge.SigningBytes(true)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(payload)
	signature, err := ecdsa.SignASN1(rand.Reader, phone, digest[:])
	if err != nil {
		t.Fatal(err)
	}

	decision := network.HostApprovalDecision{Nonce: challenge.Nonce, Signature: signature}
	if !session.CompleteHostApproval(ctx, decision) || session.CompleteHostApproval(ctx, decision) {
		t.Fatal("the scoped macOS action should be dispatched exactly once")
	}

	if count := executions.Load(); count != 1 {
		t.Fatalf("native action dispatched %d times", count)
	}

	proof := firstExecution.Load()
	if proof == nil {
		t.Fatal("native action did not capture an approval proof")
	}
	if proof.Request.Nonce != challenge.Nonce || proof.Request.HostPlatform != "darwin" ||
		proof.Request.OperationDigest != challenge.OperationDigest {
		t.Fatal("the native action received a different approval request")
	}

	if status := request(code); status != http.StatusForbidden {
		t.Fatalf("replayed pairing code returned %d", status)
	}

	var unrelatedRequests atomic.Int64
	unrelated := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unrelatedRequests.Add(1)
		http.NotFound(w, r)
	}))
	defer unrelated.Close()

	if _, _, err := network.Unlock(ctx, unrelated.URL, enrollment); err == nil ||
		err.Error() != "the network address does not match the invitation" || unrelatedRequests.Load() != 0 {
		t.Fatalf("wrong origin produced %d requests and error %v", unrelatedRequests.Load(), err)
	}
	unlocked, visible, err := network.Unlock(ctx, server.URL, enrollment)
	if err != nil || len(visible) != len(environments) {
		t.Fatalf("saved enrollment should obtain a fresh session without reusing its QR: %v", err)
	}
	expectOldMobileSessionRejected(t, session)
	control, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	if _, err := unlocked.Environments(control); err != nil {
		t.Fatalf("the new session could not refresh: %v", err)
	}

	if err := unlocked.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := network.Unlock(ctx, server.URL, data); err == nil {
		t.Fatal("unlock accepted a pairing QR in place of the enrollment")
	}
}

func TestPairingRequiresFreshCodeAfterRedemptionMayHaveSucceeded(t *testing.T) {
	for _, fixture := range []struct {
		name        string
		interrupted bool
	}{
		{name: "interrupted enrollment response", interrupted: true},
		{name: "sign-in failure after redemption"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			var redemptions atomic.Int64
			var signIns atomic.Int64
			mux := http.NewServeMux()
			server := httptest.NewTLSServer(mux)
			defer server.Close()

			scratch := filepath.Join(t.TempDir(), "network")
			if err := remote.PrivateDirectory(scratch); err != nil {
				t.Fatal(err)
			}
			broker, invitation, err := createFixture(scratch, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			invitation.TestCertificate = server.Certificate().Raw
			pairing, err := qrPairing(scratch, invitation, inventoryOnly(broker))
			if err != nil {
				t.Fatal(err)
			}

			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case network.PairingPath:
					redemptions.Add(1)
					if fixture.interrupted {
						w.Header().Set("Content-Length", "20")
						_, _ = io.WriteString(w, "{}")
						return
					}
				case remote.ScopedSignInPath:
					signIns.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				pairing.ServeHTTP(w, r)
			})

			qr, err := os.ReadFile(filepath.Join(scratch, pairingName))
			if err != nil {
				t.Fatal(err)
			}
			session, _, enrollment, err := network.Pair(ctx, qr)
			expectedSignIns := int64(1)
			if fixture.interrupted {
				expectedSignIns = 0
			}
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "fresh pairing code") ||
				strings.Contains(err.Error(), "Sign in again") || session != nil || enrollment != nil || redemptions.Load() != 1 || signIns.Load() != expectedSignIns {
				t.Fatalf("uncertain redemption produced session %t, enrollment %t, redemptions %d, sign-ins %d, error %v",
					session != nil, enrollment != nil, redemptions.Load(), signIns.Load(), err)
			}
		})
	}
}

func TestPairingRetriesRevocationAfterDiscoveryFailure(t *testing.T) {
	for _, confirm := range []bool{true, false} {
		name := "unconfirmed revocation"
		if confirm {
			name = "confirmed revocation"
		}

		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			var revocations atomic.Int64
			var signIns atomic.Int64
			var requests atomic.Int64
			var allowRevocation atomic.Bool
			allowRevocation.Store(confirm)
			var issued atomic.Pointer[remote.ScopedSession]
			var redeemedFingerprint atomic.Pointer[string]
			mux := http.NewServeMux()
			server := httptest.NewTLSServer(mux)
			defer server.Close()

			scratch := filepath.Join(t.TempDir(), "network")
			if err := remote.PrivateDirectory(scratch); err != nil {
				t.Fatal(err)
			}
			broker, invitation, err := createFixture(scratch, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			invitation.TestCertificate = server.Certificate().Raw
			pairing, err := qrPairing(scratch, invitation, inventoryOnly(broker))
			if err != nil {
				t.Fatal(err)
			}

			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				switch r.URL.Path {
				case network.PairingPath, remote.ScopedSignInPath:
					if r.URL.Path == remote.ScopedSignInPath {
						signIns.Add(1)
					}

					record := httptest.NewRecorder()
					pairing.ServeHTTP(record, r)
					if record.Code == http.StatusOK {
						if r.URL.Path == network.PairingPath {
							fingerprint := remote.Hash(record.Body.String())
							redeemedFingerprint.Store(&fingerprint)
						} else {
							var result remote.ScopedSession
							if json.Unmarshal(record.Body.Bytes(), &result) == nil {
								issued.Store(&result)
							}
						}
					}
					maps.Copy(w.Header(), record.Header())
					w.WriteHeader(record.Code)
					_, _ = w.Write(record.Body.Bytes())
					return
				case "/v1/nodes":
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				case remote.ScopedSignOutPath:
					if revocations.Add(1) == 1 || !allowRevocation.Load() {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
				pairing.ServeHTTP(w, r)
			})

			qr, err := os.ReadFile(filepath.Join(scratch, pairingName))
			if err != nil {
				t.Fatal(err)
			}

			session, environments, enrollment, recovery, err := network.PairWithRecovery(ctx, qr)
			defer clear(recovery)
			if err == nil || session != nil || environments != nil || enrollment != nil || revocations.Load() != 2 {
				t.Fatalf("discovery failure produced session %t, enrollment %t, revocations %d, error %v",
					session != nil, enrollment != nil, revocations.Load(), err)
			}
			issuedSession := issued.Load()
			if issuedSession == nil || issuedSession.Token == "" {
				t.Fatal("the broker did not issue a session before discovery failed")
			}
			var pending *network.UnconfirmedRevocationError
			if errors.As(err, &pending) == confirm {
				t.Fatalf("unexpected typed rollback result: %v", err)
			}
			if confirm && len(recovery) != 0 {
				t.Fatal("a confirmed rollback returned a protected recovery capsule")
			}
			if !confirm {
				if pending.Origin != server.URL || pending.SessionHash != remote.Hash(issuedSession.Token) {
					t.Fatal("unconfirmed rollback did not retain the correct broker and issued session identity")
				}
				fingerprint := redeemedFingerprint.Load()
				if fingerprint == nil || pending.EnrollmentFingerprint != *fingerprint {
					t.Fatal("unconfirmed rollback did not identify the exact redeemed enrollment")
				}
			}

			client, err := remote.NewWorkerClient(contract.WorkerConfig{
				Endpoint: server.URL, Token: issuedSession.Token, BrokerKey: invitation.BrokerKey,
				MachineKey: invitation.Identity.PublicKey, MachinePrivateKey: invitation.Identity.PrivateKey,
			})
			if err != nil {
				t.Fatal(err)
			}
			client.HTTP = server.Client()
			if !confirm {
				if err := client.Call(ctx, remote.ScopedStatusPath, struct{}{}, nil); err != nil {
					t.Fatalf("unconfirmed rollback unexpectedly revoked the issued session: %v", err)
				}

				var capsule struct {
					Enrollment []byte `json:"enrollment"`
				}
				if err := json.Unmarshal(recovery, &capsule); err != nil {
					t.Fatal(err)
				}
				defer clear(capsule.Enrollment)
				if remote.Hash(string(capsule.Enrollment)) != pending.EnrollmentFingerprint ||
					bytes.Contains(capsule.Enrollment, []byte(issuedSession.Token)) {
					t.Fatal("recovery did not preserve only the original enrollment credential")
				}

				before := requests.Load()
				if session, _, err := network.Unlock(ctx, pending.Origin, recovery); err == nil || session != nil {
					t.Fatal("the recovery capsule was accepted for normal sign-in")
				}
				for _, mismatch := range []struct{ origin, fingerprint, digest string }{
					{"https://other.example", pending.EnrollmentFingerprint, pending.SessionHash},
					{pending.Origin, remote.Hash("other enrollment"), pending.SessionHash},
					{pending.Origin, pending.EnrollmentFingerprint, remote.Hash("other session")},
				} {
					err := network.RetryPairingRevocation(ctx, mismatch.origin, recovery,
						mismatch.fingerprint, mismatch.digest)
					if err == nil {
						t.Fatal("the recovery capsule was accepted for a different warning")
					}
				}

				err := network.RetryPairingRevocation(ctx, pending.Origin, capsule.Enrollment,
					pending.EnrollmentFingerprint, pending.SessionHash)
				if err == nil || requests.Load() != before {
					t.Fatal("invalid recovery reached the broker")
				}

				signInsBeforeRetry := signIns.Load()
				err = network.RetryPairingRevocation(ctx, pending.Origin, recovery,
					pending.EnrollmentFingerprint, pending.SessionHash)
				if err == nil {
					t.Fatal("a transport failure was reported as confirmed revocation")
				}

				if signIns.Load() != signInsBeforeRetry {
					t.Fatal("failed recovery attempted a new sign-in")
				}

				allowRevocation.Store(true)
				err = network.RetryPairingRevocation(ctx, pending.Origin, recovery,
					pending.EnrollmentFingerprint, pending.SessionHash)
				if err != nil {
					t.Fatalf("the exact recovery capsule could not revoke the session: %v", err)
				}
				if signIns.Load() != signInsBeforeRetry {
					t.Fatal("successful recovery attempted a new sign-in")
				}
			}

			probe, stop := context.WithTimeout(ctx, 3*time.Second)
			defer stop()
			if err := client.Call(probe, remote.ScopedStatusPath, struct{}{}, nil); !errors.Is(err, remote.ErrMachineAdmissionRejected) || probe.Err() != nil {
				t.Fatalf("broker did not reject the issued session after confirmed rollback: %v", err)
			}
		})
	}
}

func TestSavedEnrollmentRetriesOnlyTheOriginalSignOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var revocations atomic.Int64
	var requests atomic.Int64
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	scratch := filepath.Join(t.TempDir(), "network")
	if err := remote.PrivateDirectory(scratch); err != nil {
		t.Fatal(err)
	}

	broker, invitation, err := createFixture(scratch, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	invitation.TestCertificate = server.Certificate().Raw
	pairing, err := qrPairing(scratch, invitation, inventoryOnly(broker))
	if err != nil {
		t.Fatal(err)
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == remote.ScopedSignOutPath && revocations.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		pairing.ServeHTTP(w, r)
	})

	qr, err := os.ReadFile(filepath.Join(scratch, pairingName))
	if err != nil {
		t.Fatal(err)
	}

	session, _, enrollment, err := network.Pair(ctx, qr)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(enrollment)

	var pending *network.UnconfirmedRevocationError
	if err := session.SignOut(ctx); !errors.As(err, &pending) || pending.Origin != server.URL {
		t.Fatalf("expected the original session's pending revocation, got %v", err)
	}

	if _, err := session.Environments(ctx); err != nil {
		t.Fatalf("expected the interrupted sign-out to leave the old session active: %v", err)
	}
	if pending.EnrollmentFingerprint != remote.Hash(string(enrollment)) {
		t.Fatal("the pending revocation did not identify the original enrollment")
	}
	attempts := requests.Load()
	if err := network.RetryRevocation(ctx, pending.Origin, enrollment, remote.Hash("different enrollment"), pending.SessionHash); err == nil ||
		requests.Load() != attempts {
		t.Fatal("the retry accepted a different enrollment fingerprint")
	}
	if err := network.RetryRevocation(ctx, pending.Origin, enrollment, pending.EnrollmentFingerprint, pending.SessionHash); err != nil {
		t.Fatal(err)
	}
	expectOldMobileSessionRejected(t, session)

	newSession, _, err := network.Unlock(ctx, pending.Origin, enrollment)
	if err != nil {
		t.Fatal(err)
	}
	defer newSession.SignOut(ctx)

	if err := network.RetryRevocation(ctx, pending.Origin, enrollment, pending.EnrollmentFingerprint, pending.SessionHash); err != nil {
		t.Fatal(err)
	}
	probe, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if _, err := newSession.Environments(probe); err != nil {
		t.Fatalf("retry disturbed the newer session: %v", err)
	}
}

func TestUnsavedPairingRollbackRecoversOnlyTheIssuedSession(t *testing.T) {
	for _, test := range []struct {
		name            string
		failedRevokes   int64
		wrongCredential bool
		wantRecovery    bool
		wantAttempts    int64
	}{
		{name: "confirmed session sign-out", wantAttempts: 1},
		{name: "confirmed enrollment revoke", failedRevokes: 1, wantAttempts: 2},
		{name: "both acknowledgements missing", failedRevokes: 2, wantRecovery: true, wantAttempts: 2},
		{name: "wrong enrollment", failedRevokes: 1, wrongCredential: true, wantAttempts: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			mux := http.NewServeMux()
			server := httptest.NewTLSServer(mux)
			defer server.Close()
			scratch := filepath.Join(t.TempDir(), "network")
			if err := remote.PrivateDirectory(scratch); err != nil {
				t.Fatal(err)
			}

			broker, invitation, err := createFixture(scratch, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			invitation.TestCertificate = server.Certificate().Raw
			pairing, err := qrPairing(scratch, invitation, inventoryOnly(broker))
			if err != nil {
				t.Fatal(err)
			}

			var revocations atomic.Int64
			var signIns atomic.Int64
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case remote.ScopedSignInPath:
					signIns.Add(1)
				case remote.ScopedSignOutPath:
					if revocations.Add(1) <= test.failedRevokes {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
				pairing.ServeHTTP(w, r)
			})

			qr, err := os.ReadFile(filepath.Join(scratch, pairingName))
			if err != nil {
				t.Fatal(err)
			}
			session, _, enrollment, err := network.Pair(ctx, qr)
			if err != nil {
				t.Fatal(err)
			}
			defer clear(enrollment)

			rollbackEnrollment := enrollment
			if test.wrongCredential {
				rollbackEnrollment = []byte("a different enrollment")
			}
			recovery, err := session.RollbackPairing(ctx, rollbackEnrollment)
			defer clear(recovery)
			if (len(recovery) > 0) != test.wantRecovery || revocations.Load() != test.wantAttempts || signIns.Load() != 1 {
				t.Fatalf("rollback returned recovery %t, %d revokes, %d sign-ins, error %v",
					len(recovery) > 0, revocations.Load(), signIns.Load(), err)
			}

			if test.wantRecovery || test.wrongCredential {
				var pending *network.UnconfirmedRevocationError
				if !errors.As(err, &pending) || pending.Origin != server.URL ||
					pending.EnrollmentFingerprint != remote.Hash(string(enrollment)) {
					t.Fatalf("rollback lost the exact recovery identity: %v", err)
				}
				if _, err := session.Environments(ctx); err != nil {
					t.Fatalf("the interrupted rollback unexpectedly revoked the session: %v", err)
				}
				if test.wrongCredential {
					return
				}

				if err := network.RetryPairingRevocation(ctx, pending.Origin, recovery,
					pending.EnrollmentFingerprint, pending.SessionHash); err != nil {
					t.Fatalf("the protected capsule did not revoke the original session: %v", err)
				}
			} else if err != nil {
				t.Fatalf("confirmed rollback produced an error: %v", err)
			}

			expectOldMobileSessionRejected(t, session)
			if signIns.Load() != 1 {
				t.Fatal("rollback or recovery created a new signed-in session")
			}
		})
	}
}

func expectOldMobileSessionRejected(t *testing.T, session *network.Session) {
	t.Helper()
	probe, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	if _, err := session.Environments(probe); !errors.Is(err, network.ErrSessionExpired) || probe.Err() != nil {
		t.Fatalf("expected the broker to reject the old session: %v", err)
	}
}

func TestPAMPreviewRejectsUnusableProbeAndConfigurationPaths(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the PAM preview runs on Linux")
	}

	directory := t.TempDir()
	probe := filepath.Join(directory, "native-probe")
	if _, err := configurePAMApproval(directory, probe, network.Invitation{}); err == nil ||
		!strings.Contains(err.Error(), "inspect the PAM preview probe") {
		t.Fatalf("missing probe was not reported during setup: %v", err)
	}
	if err := os.WriteFile(probe, []byte("unused probe fixture"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := validatePAMScratchPath("/tmp/dockpipe-preview"); err != nil {
		t.Fatalf("clean PAM configuration path was rejected: %v", err)
	}

	for _, name := range []string{"preview#comment", "preview\\continuation", "preview path"} {
		scratch := filepath.Join(directory, name)
		if err := validatePAMScratchPath(scratch); err == nil {
			t.Fatalf("the scratch path guard accepted %q", name)
		}
		if err := os.Mkdir(scratch, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := configurePAMApproval(scratch, probe, network.Invitation{}); err == nil ||
			!strings.Contains(err.Error(), "scratch paths must avoid") {
			t.Fatalf("invalid PAM configuration path %q was not rejected: %v", name, err)
		}
	}
}
