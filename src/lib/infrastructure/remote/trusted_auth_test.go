//go:build linux || darwin

package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func trustedFixture(t *testing.T) (*bindingFixture, *Client, *ecdsa.PrivateKey) {
	t.Helper()
	f := desktopBindingFixture(t)
	phone := f.reviewClient(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	pin, err := contract.MobileApprovalDeviceFingerprint(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	policy := DesktopForwarding{
		TrustedPhoneAuth:    true,
		LocalPromptOnDemand: true,
		Approver:            remoteidentity.Fingerprint(phone.Identity.PublicKey),
		BiometricKey:        pin,
	}
	if err := f.broker.EnableHostApprovals(f.job.Node, policy); err != nil {
		t.Fatal(err)
	}
	return f, phone, key
}

func TestTrustedHostAuth(t *testing.T) {
	for _, scenario := range []string{"phone", "local", "phone deny", "local deny", "cancel", "lock", "expired", "race", "revoked"} {
		t.Run(scenario, func(t *testing.T) {
			f, phone, key := trustedFixture(t)
			f.platform.mutex.Lock()
			initialCalls := f.platform.authCalls
			f.platform.mutex.Unlock()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			call := func(action, digest string) error {
				_, err := f.sender.securityCall(ctx, SecurityRequest{Action: action, Digest: digest})
				return err
			}

			result := make(chan error, 1)
			requestCtx, stop := context.WithCancel(ctx)
			defer stop()
			go func() {
				_, err := f.sender.securityCall(requestCtx, SecurityRequest{Action: "host-approval", Permission: "dockpipe-auth"})
				result <- err
			}()

			review := waitHostRequest(t, ctx, phone, result)
			digest := review.Digest()
			local, err := f.sender.securityCall(ctx, SecurityRequest{Action: "local-review"})
			if err != nil || local.Review == nil || local.Review.Digest() != digest || call("local-approve", Hash("stale")) == nil {
				t.Fatal("local review was not bound to the same pending request")
			}

			decide := func(decision string, proof *BindingProof) error {
				return phone.Call(ctx, BindingDecisionPath, BindingDecision{Digest: digest, Decision: decision, Proof: proof}, nil)
			}
			if decide("approve", nil) == nil {
				t.Fatal("accepted session without biometric proof")
			}
			proof := signFixtureReview(t, key, review)
			switch scenario {
			case "cancel":
				stop()
			case "lock":
				f.broker.security.Lock()
			case "expired":
				a := f.broker.security
				a.mutex.Lock()
				expires := a.hostReview.review.Expires
				a.now = func() time.Time { return expires }
				a.mutex.Unlock()
				if decide("approve", proof) == nil || call("local-approve", digest) == nil {
					t.Fatal("accepted expired request")
				}
				stop()
			case "revoked":
				f.broker.mutex.Lock()
				f.broker.state.AccessPolicy = nil
				f.broker.mutex.Unlock()
				if decide("approve", proof) == nil {
					t.Fatal("accepted revoked phone")
				}
				stop()
			case "phone deny":
				err = decide("deny", nil)
			case "local deny":
				err = call("local-deny", digest)
			case "local":
				err = call("local-approve", digest)
			case "race":
				started := make(chan struct{})
				f.platform.mutex.Lock()
				f.platform.authenticate = func(prompt context.Context) error {
					close(started)
					<-prompt.Done()
					return prompt.Err()
				}
				f.platform.mutex.Unlock()
				completed := make(chan error, 1)
				go func() { completed <- call("local-approve", digest) }()
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("local prompt not started")
				}
				err = decide("approve", proof)
				if <-completed == nil {
					t.Fatal("second winner")
				}
			case "phone":
				err = decide("approve", proof)
			}
			if err != nil {
				t.Fatal(err)
			}

			want := scenario == "phone" || scenario == "local" || scenario == "race"
			if err := <-result; (err == nil) != want {
				t.Fatal("wrong authentication outcome", err)
			}
			if scenario != "cancel" && scenario != "expired" && scenario != "revoked" && (decide("approve", proof) == nil || call("local-approve", digest) == nil) {
				t.Fatal("accepted replay")
			}
			f.platform.mutex.Lock()
			defer f.platform.mutex.Unlock()
			expectedCalls := initialCalls
			if scenario == "local" || scenario == "race" {
				expectedCalls++
			}
			if f.platform.authCalls != expectedCalls {
				t.Fatal("unexpected OS prompt count")
			}
		})
	}
}

func TestTrustedAuthPolicy(t *testing.T) {
	f := desktopBindingFixture(t)
	for _, policy := range []DesktopForwarding{
		{LocalPromptOnDemand: true, Enroll: true},
		{TrustedPhoneAuth: true, Approver: "network"},
		{TrustedPhoneAuth: true, Approver: Hash("phone")},
		{TrustedPhoneAuth: true, Enroll: true, AllowNetwork: true},
		{TrustedPhoneAuth: true, Enroll: true, StepUp: func(context.Context) error { return nil }},
	} {
		if f.broker.EnableHostApprovals(f.job.Node, policy) == nil {
			t.Fatal("accepted unsafe policy")
		}
	}
	if err := f.broker.EnableHostApprovals(f.job.Node, DesktopForwarding{Approver: Hash("phone"), BiometricKey: Hash("pin")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.broker.security.beginHostReview(1, "client", "dockpipe-auth"); err == nil {
		t.Fatal("alternative enabled without explicit policy")
	}
}
