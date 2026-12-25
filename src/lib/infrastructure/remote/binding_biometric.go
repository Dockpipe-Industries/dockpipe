package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

// The desktop pins the signing key independently of the scoped session.
// The device supplies only the public key and a per-operation signature.
type BindingProof struct {
	PublicKey []byte `json:"public_key"`
	Signature []byte `json:"signature"`
}

func (review BindingReview) biometricRequest() contract.MobileApprovalRequest {
	host := review.Job.Target.Fingerprint
	operation := "workflow-bindings"
	if review.Host != nil {
		host = review.Host.Host.Fingerprint
		operation = review.Host.Permission
	}
	return contract.MobileApprovalRequest{
		BrokerFingerprint: review.Broker,
		HostFingerprint:   host,
		HostPlatform:      review.BrokerPlatform,
		DeviceFingerprint: review.BiometricKey,
		Operation:         operation,
		OperationDigest:   review.Digest(),
		PolicyRevision:    review.Scope,
		Nonce:             review.Nonce,
		IssuedAt:          review.Expires.Add(-2 * time.Minute),
		ExpiresAt:         review.Expires,
	}
}

// BindingSigningBytes is computed from the authenticated review, never from
// caller-supplied signing bytes. The same contract is reconstructed at admission.
func (review BindingReview) BindingSigningBytes() ([]byte, error) {
	return review.biometricRequest().SigningBytes(true)
}

func (state *bindingReviewState) acceptBiometric(now time.Time, decision BindingDecision) bool {
	if decision.Decision == "deny" || state.biometric == nil {
		return decision.Proof == nil
	}
	if decision.Proof == nil {
		return false
	}

	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), decision.Proof.PublicKey)
	if err != nil {
		return false
	}
	approved, err := state.biometric.Consume(now, true, key, decision.Proof.Signature)
	return err == nil && approved
}
