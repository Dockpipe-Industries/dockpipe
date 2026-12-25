package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"os"
	"runtime"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// Exercise the host collector and signed session on each native runner.
// The local authenticator is a fixture, so CI never opens OS prompts.
func TestTrustedPlatformAuth(t *testing.T) {
	for _, decision := range []string{"local", "phone", "deny"} {
		t.Run(decision, func(t *testing.T) {
			_, broker, _, server := testBroker(t)
			a := broker.security
			a.checkReviewer = func(state *bindingReviewState) bool {
				broker.mutex.Lock()
				defer broker.mutex.Unlock()
				return broker.bindingReviewerCurrent(state)
			}

			machine := remoteidentityMustNew(t)
			host := contract.ConnectionMember{Node: "workstation", Fingerprint: remoteidentity.Fingerprint(machine.PublicKey)}
			broker.state.Nodes[host.Node] = Enrollment{MachineKey: machine.PublicKey, TokenHash: Hash("fixture")}
			phone := scopedReviewClient(t, broker, server.URL, host, "phone")
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			pin, err := contract.MobileApprovalDeviceFingerprint(&key.PublicKey)
			if err != nil {
				t.Fatal(err)
			}

			policy := DesktopForwarding{
				TrustedPhoneAuth: true,
				BiometricKey:     pin,
				Approver:         remoteidentity.Fingerprint(phone.Identity.PublicKey),
			}
			if err := broker.EnableHostApprovals(host.Node, policy); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				result <- a.requestHostApproval(ctx, os.Getpid(), "dockpipe-auth")
			}()

			review := waitHostRequest(t, ctx, phone, result)
			if review.BrokerPlatform != runtime.GOOS || review.Host == nil || review.Host.Host != host || review.Host.PID != os.Getpid() || review.Host.Permission != "dockpipe-auth" {
				t.Fatal("wrong native review")
			}

			if decision == "local" {
				err = a.decideLocalReview(ctx, os.Getpid(), review.Digest(), true)
			} else {
				reply := BindingDecision{Digest: review.Digest(), Decision: "deny"}
				if decision == "phone" {
					reply.Decision = "approve"
					reply.Proof = signFixtureReview(t, key, review)
				}
				err = phone.Call(ctx, BindingDecisionPath, reply, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := <-result; (err == nil) != (decision != "deny") {
				t.Fatal("unexpected host outcome", err)
			}
		})
	}
}

func waitHostRequest(t *testing.T, ctx context.Context, phone *Client, result <-chan error) BindingReview {
	t.Helper()
	for {
		if review, err := phone.ReadBindingReview(ctx); err == nil {
			return review
		}
		select {
		case err := <-result:
			t.Fatal("request ended before phone review", err)
		case <-ctx.Done():
			t.Fatal("no pending review")
		case <-time.After(10 * time.Millisecond):
		}
	}
}
