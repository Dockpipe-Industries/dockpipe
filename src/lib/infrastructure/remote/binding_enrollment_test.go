//go:build linux || darwin

package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestBindingEnrollment(t *testing.T) {
	for _, scenario := range []string{"confirm", "deny", "lock", "sign out", "expiry", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			f := desktopBindingFixture(t)
			phone := f.reviewClient(t)
			authority := f.broker.security
			scope := Hash("reviewed project")
			policy := DesktopForwarding{
				Enroll: true,
				Scope:  scope,
				Review: func(contract.Submission, secretenv.Selection) (DesktopResolution, error) {
					t.Error("enrollment must not resolve bindings")
					return nil, errBindingDenied
				},
			}
			if err := authority.EnableDesktopForwarding(policy); err != nil {
				t.Fatal(err)
			}
			if RequestDesktopForwarding(t.Context(), f.sender, f.job, f.selection, scope) == nil {
				t.Fatal("unconfirmed phone allowed forwarding")
			}

			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			public, err := key.PublicKey.Bytes()
			if err != nil {
				t.Fatal(err)
			}

			proof := &BindingProof{PublicKey: public}
			call := func(action string, proof *BindingProof) (BindingEnrollmentReply, error) {
				var reply BindingEnrollmentReply
				err := phone.Call(t.Context(), BindingEnrollmentPath, BindingEnrollmentRequest{Action: action, Proof: proof}, &reply)
				return reply, err
			}

			reply, err := call("available", nil)
			if err != nil || !reply.Available {
				t.Fatal("enrollment not offered", err)
			}

			reply, err = call("begin", proof)
			if err != nil || reply.Challenge == nil {
				t.Fatal("no challenge", err)
			}
			payload, err := reply.Challenge.SigningBytes(true)
			if err != nil {
				t.Fatal(err)
			}

			proof.Signature = []byte("invalid")
			if _, err = call("finish", proof); err == nil {
				t.Fatal("invalid proof accepted")
			}

			digest := sha256.Sum256(payload)
			proof.Signature, err = ecdsa.SignASN1(rand.Reader, key, digest[:])
			if err != nil {
				t.Fatal(err)
			}
			if _, err = call("finish", proof); err != nil {
				t.Fatal(err)
			}
			if _, err = call("finish", proof); err == nil {
				t.Fatal("replay accepted")
			}

			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			err = f.broker.ConfirmBindingEnrollment(ctx, func(_ context.Context, code string) bool {
				if code != BindingComparisonCode(payload) || len(code) != 9 {
					t.Fatal("wrong comparison code")
				}
				switch scenario {
				case "deny":
					return false
				case "lock":
					authority.Lock()
				case "sign out":
					if err := phone.Call(ctx, ScopedSignOutPath, struct{}{}, nil); err != nil {
						t.Fatal(err)
					}
				case "expiry":
					authority.mutex.Lock()
					authority.now = func() time.Time {
						return reply.Challenge.ExpiresAt
					}
					authority.mutex.Unlock()
				case "cancel":
					cancel()
				}
				return true
			})

			authority.mutex.Lock()
			stored := authority.desktopForward
			authority.mutex.Unlock()

			if scenario != "confirm" {
				if err == nil || !stored.Enroll || stored.Approver != "" || stored.BiometricKey != "" {
					t.Fatal("failed enrollment granted access")
				}
				return
			}
			if err != nil || stored.Enroll || stored.Approver != remoteidentity.Fingerprint(phone.Identity.PublicKey) || stored.BiometricKey != Hash(string(public)) {
				t.Fatal("missing approved pins", err)
			}
			if _, err := call("begin", &BindingProof{PublicKey: public}); err == nil {
				t.Fatal("silent re-enrollment")
			}
		})
	}
}
