package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMobileApprovalDeviceFingerprint(t *testing.T) {
	// The scalar one produces the P-256 generator point.
	scalar := make([]byte, 32)
	scalar[31] = 1
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), scalar)
	if err != nil {
		t.Fatal(err)
	}

	fingerprint, err := MobileApprovalDeviceFingerprint(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	const want = "698bea63dc44a344663ff1429aea10842df27b6b991ef25866b2c6c02cdcc5be"
	if fingerprint != want {
		t.Fatalf("P-256 SEC 1 fingerprint = %s, want %s", fingerprint, want)
	}

	otherKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		key  *ecdsa.PublicKey
	}{
		{name: "nil key"},
		{name: "missing X", key: &ecdsa.PublicKey{Curve: elliptic.P256(), Y: big.NewInt(1)}},
		{name: "missing Y", key: &ecdsa.PublicKey{Curve: elliptic.P256(), X: big.NewInt(1)}},
		{name: "off curve", key: &ecdsa.PublicKey{Curve: elliptic.P256(), X: big.NewInt(1), Y: big.NewInt(1)}},
		{name: "wrong curve", key: &otherKey.PublicKey},
	} {
		t.Run(test.name, func(t *testing.T) {
			if fingerprint, err := MobileApprovalDeviceFingerprint(test.key); fingerprint != "" || err == nil {
				t.Fatalf("malformed key returned fingerprint %q and error %v", fingerprint, err)
			}
		})
	}
}

func TestMobileApprovalBindsAndConsumesOneDecisionAcrossPlatforms(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := MobileApprovalDeviceFingerprint(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	for _, platform := range []string{"linux", "darwin", "windows"} {
		t.Run(platform, func(t *testing.T) {
			request := MobileApprovalRequest{
				BrokerFingerprint: strings.Repeat("a", 64),
				HostFingerprint:   strings.Repeat("b", 64),
				HostPlatform:      platform,
				DeviceFingerprint: fingerprint,
				Operation:         "service-restart",
				OperationDigest:   strings.Repeat("c", 64),
				PolicyRevision:    strings.Repeat("d", 64),
				Nonce:             strings.Repeat("e", 64),
				IssuedAt:          now,
				ExpiresAt:         now.Add(time.Minute),
			}
			sign := func(request MobileApprovalRequest, approved bool) []byte {
				t.Helper()
				payload, err := request.SigningBytes(approved)
				if err != nil {
					t.Fatal(err)
				}
				digest := sha256.Sum256(payload)
				signature, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
				if err != nil {
					t.Fatal(err)
				}
				return signature
			}

			pending, err := NewPendingMobileApproval(request)
			if err != nil {
				t.Fatal(err)
			}
			signature := sign(request, true)
			if _, err := pending.Consume(now, false, &key.PublicKey, signature); err == nil {
				t.Fatal("accepted a changed decision")
			}
			otherHost := request
			otherHost.HostFingerprint = strings.Repeat("f", 64)
			otherPlatform := request
			otherPlatform.HostPlatform = "linux"
			if platform == "linux" {
				otherPlatform.HostPlatform = "windows"
			}
			for _, changed := range []MobileApprovalRequest{otherHost, otherPlatform} {
				if _, err := pending.Consume(now, true, &key.PublicKey, sign(changed, true)); err == nil {
					t.Fatal("accepted a decision for a different host")
				}
			}
			if _, err := pending.Consume(request.ExpiresAt, true, &key.PublicKey, signature); err == nil {
				t.Fatal("accepted an expired decision")
			}

			var accepted atomic.Int32
			var callers sync.WaitGroup
			for range 8 {
				callers.Go(func() {
					approved, err := pending.Consume(now, true, &key.PublicKey, signature)
					if err == nil && approved {
						accepted.Add(1)
					}
				})
			}
			callers.Wait()
			if accepted.Load() != 1 {
				t.Fatalf("accepted %d copies of the same approval", accepted.Load())
			}

			denied, err := NewPendingMobileApproval(request)
			if err != nil {
				t.Fatal(err)
			}
			if approved, err := denied.Consume(now, false, &key.PublicKey, sign(request, false)); err != nil || approved {
				t.Fatalf("signed Deny did not consume the request: approved=%v err=%v", approved, err)
			}
			if _, err := denied.Consume(now, true, &key.PublicKey, signature); err == nil {
				t.Fatal("accepted approval after a signed denial")
			}
		})
	}
}
