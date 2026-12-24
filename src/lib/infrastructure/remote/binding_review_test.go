//go:build linux || darwin

package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func (f *bindingFixture) reviewClient(t *testing.T) *Client {
	t.Helper()
	return f.namedReviewClient(t, "review-device")
}

func (f *bindingFixture) namedReviewClient(t *testing.T, node string) *Client {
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
		Destination: contract.ConnectionMember{Node: f.job.Node, Fingerprint: f.job.Target.Fingerprint},
		Grants:      []contract.AccessGrant{{Feature: "terminal.restricted", Scope: "limit", Roots: []string{"project"}}},
	}
	policy := contract.AccessPolicy{Name: "fixture", Rules: []contract.AccessRule{rule}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}

	f.broker.mutex.Lock()
	f.broker.state.Nodes[source.Node] = Enrollment{TokenHash: Hash("fixture"), MachineKey: device.PublicKey}
	if f.broker.state.AccessPolicy == nil {
		f.broker.state.AccessPolicy = &policy
	} else {
		f.broker.state.AccessPolicy.Rules = append(f.broker.state.AccessPolicy.Rules, rule)
	}
	f.broker.mutex.Unlock()

	reviewer, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: f.config.Endpoint, Token: token, MachineKey: client.PublicKey,
		MachinePrivateKey: client.PrivateKey, BrokerKey: f.config.BrokerKey,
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

func TestBindingDeviceReview(t *testing.T) {
	for _, scenario := range []string{"approve", "network", "revoked", "deny", "biometric", "biometric deny", "step-up denied", "sign out", "lock", "expired", "offline"} {
		t.Run(scenario, func(t *testing.T) {
			f := desktopBindingFixture(t)
			device := f.reviewClient(t)
			scope := Hash("reviewed")
			var resolved, stepped atomic.Bool
			policy := DesktopForwarding{
				Scope: scope, Approver: remoteidentity.Fingerprint(device.Identity.PublicKey),
				StepUp: func(ctx context.Context) error {
					stepped.Store(true)
					if probe := os.Getenv("DOCKPIPE_TEST_BINDING_PAM_PROBE"); probe != "" {
						return isolatedBindingPAM(ctx, probe, scenario == "step-up denied")
					}

					if scenario == "step-up denied" {
						return errors.New("denied")
					}
					return nil
				},
				Review: func(contract.Submission, secretenv.Selection) (DesktopResolution, error) {
					return func(context.Context) (map[string]string, error) {
						resolved.Store(true)
						return map[string]string{"TOKEN": f.value}, nil
					}, nil
				},
			}
			if scenario == "network" || scenario == "revoked" {
				policy.Approver = "network"
				f.broker.mutex.Lock()
				rule := &f.broker.state.AccessPolicy.Rules[0]
				rule.Grants = []contract.AccessGrant{{Feature: "approvals.bindings", Bundles: []string{f.job.BundleHash}}}
				err := f.broker.state.AccessPolicy.Validate()
				f.broker.mutex.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			}

			var signingKey *ecdsa.PrivateKey
			if scenario == "biometric" || scenario == "biometric deny" {
				key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				signingKey = key
				policy.BiometricKey, err = contract.MobileApprovalDeviceFingerprint(&key.PublicKey)
				if err != nil {
					t.Fatal(err)
				}
			}

			authority := f.broker.security
			if err := authority.EnableDesktopForwarding(policy); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- RequestDesktopForwarding(ctx, f.sender, f.job, f.selection, scope)
			}()

			var review BindingReview
			for {
				var err error
				review, err = device.ReadBindingReview(ctx)
				if err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatal("unexpected early result", err)
				case <-ctx.Done():
					t.Fatal("missing review")
				case <-time.After(10 * time.Millisecond):
				}
			}
			hint, err := device.ApprovalInbox(ctx)
			if err != nil || hint.Digest != review.Digest() {
				t.Fatal("missing or mismatched approval hint")
			}
			if review.Job != f.job || review.Scope != scope || !review.RequirePAM || resolved.Load() {
				t.Fatal("review did not precede resolution")
			}
			if scenario == "offline" {
				cancel()
				if <-done == nil || resolved.Load() {
					t.Fatal("offline approval accepted")
				}
				return
			}

			decision := BindingDecision{Digest: Hash("different"), Decision: "approve"}
			if err := device.Call(ctx, BindingDecisionPath, decision, nil); err == nil {
				t.Fatal("wrong digest accepted")
			}
			decision.Digest = review.Digest()
			switch scenario {
			case "biometric":
				if device.Call(ctx, BindingDecisionPath, decision, nil) == nil {
					t.Fatal("session alone satisfied biometric approval")
				}
				other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if err != nil {
					t.Fatal(err)
				}

				changed := review
				changed.Nonce = Hash("previous operation")
				changedJob := review
				changedJob.Job.ID = "other"
				for _, proof := range []*BindingProof{
					{},
					signFixtureReview(t, other, review),
					signFixtureReview(t, signingKey, changed),
					signFixtureReview(t, signingKey, changedJob),
				} {
					decision.Proof = proof
					if device.Call(ctx, BindingDecisionPath, decision, nil) == nil || stepped.Load() || resolved.Load() {
						t.Fatal("invalid biometric proof admitted")
					}
				}
				decision.Proof = signFixtureReview(t, signingKey, review)
			case "deny", "biometric deny":
				decision.Decision = "deny"
			case "revoked":
				f.broker.mutex.Lock()
				f.broker.state.AccessPolicy.Rules[0].Grants[0].Bundles = []string{Hash("different")}
				f.broker.mutex.Unlock()
			case "lock":
				authority.Lock()
			case "expired":
				authority.mutex.Lock()
				authority.forward.deadline = authority.now().Add(-time.Minute)
				authority.mutex.Unlock()
			}
			err = device.Call(ctx, BindingDecisionPath, decision, nil)
			invalidated := scenario == "revoked" || scenario == "lock" || scenario == "expired"
			if (err != nil) != invalidated {
				t.Fatal("unexpected decision outcome", err)
			}
			if device.Call(ctx, BindingDecisionPath, decision, nil) == nil {
				t.Fatal("decision replay accepted")
			}

			if scenario == "revoked" {
				cancel()
			}
			wantResolution := scenario == "network" || scenario == "approve" || scenario == "sign out" || scenario == "biometric"
			if err := <-done; (err == nil) != wantResolution || resolved.Load() != wantResolution || stepped.Load() != (wantResolution || scenario == "step-up denied") {
				t.Fatal("incorrect authorization outcome", err)
			}
			if !wantResolution {
				return
			}
			job := f.assign(t)
			if scenario == "sign out" {
				if err := device.Call(ctx, ScopedSignOutPath, struct{}{}, nil); err != nil {
					t.Fatal(err)
				}
			}
			values, err := receiveBindings(ctx, f.worker, job)
			if scenario == "sign out" {
				if err == nil {
					t.Fatal("signed-out device authorized a handoff")
				}
			} else if err != nil || values["TOKEN"] != f.value {
				t.Fatal("approved handoff failed", err)
			}
		})
	}
}

// Opt-in integration with the existing Linux preview probe. Its private PAM
// configuration is only used by pam_start_confdir in this child process.
func isolatedBindingPAM(ctx context.Context, probe string, deny bool) error {
	if !filepath.IsAbs(probe) {
		return errors.New("expected an absolute test probe path")
	}

	directory, err := os.MkdirTemp("", "binding-pam-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)

	module := "pam_permit.so"
	if deny {
		module = "pam_deny.so"
	}
	path := filepath.Join(directory, "dockpipe-mobile-preview")
	if err := os.WriteFile(path, []byte("auth required "+module+"\n"), 0600); err != nil {
		return err
	}
	return exec.CommandContext(ctx, probe, directory).Run()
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
