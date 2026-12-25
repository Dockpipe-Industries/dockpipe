package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"runtime"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const BindingEnrollmentPath = "/v1/binding-enrollment"

type BindingEnrollmentRequest struct {
	Action string        `json:"action"`
	Proof  *BindingProof `json:"proof,omitempty"`
}

type BindingEnrollmentReply struct {
	Available bool                            `json:"available"`
	Challenge *contract.MobileApprovalRequest `json:"challenge,omitempty"`
}

type bindingEnrollment struct {
	request    contract.MobileApprovalRequest
	session    string
	generation uint64
	proof      *contract.PendingMobileApproval
	verified   bool
}

// Both sides derive the comparison code from the exact signed transcript.
// It is never accepted as a credential or transmitted over the pairing link.
func BindingComparisonCode(payload []byte) string {
	digest := sha256.Sum256(payload)
	return fmt.Sprintf("%04d %04d", binary.BigEndian.Uint32(digest[:4])%10000, binary.BigEndian.Uint32(digest[4:8])%10000)
}

// Called with the broker lock held after signed scoped-session admission.
func (b *Broker) bindingEnrollment(session, client string, raw []byte) (any, error) {
	a := b.security
	var input BindingEnrollmentRequest
	if a == nil || Decode(raw, &input) != nil {
		return nil, errAccessDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()

	if !a.desktopForward.Enroll || a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked {
		return nil, errAccessDenied
	}

	now := a.now()
	pending := a.enrollment
	if pending != nil && (pending.generation != a.generation || !now.Before(pending.request.ExpiresAt) || !b.enrollmentSessionCurrent(pending)) {
		a.enrollment = nil
		pending = nil
	}
	if input.Action == "available" && input.Proof == nil {
		return BindingEnrollmentReply{Available: pending == nil || pending.session == session && !pending.verified}, nil
	}
	if input.Proof == nil || pending != nil && (pending.session != session || pending.verified) {
		return nil, errAccessDenied
	}

	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), input.Proof.PublicKey)
	if err != nil {
		return nil, errAccessDenied
	}

	switch input.Action {
	case "begin":
		if len(input.Proof.Signature) != 0 {
			return nil, errAccessDenied
		}

		nonce, err := Secret()
		if err != nil {
			return nil, errAccessDenied
		}
		fingerprint, err := contract.MobileApprovalDeviceFingerprint(key)
		if err != nil {
			return nil, errAccessDenied
		}

		request := contract.MobileApprovalRequest{
			BrokerFingerprint: remoteidentity.Fingerprint(a.audience),
			HostFingerprint:   remoteidentity.Fingerprint(client),
			HostPlatform:      runtime.GOOS,
			DeviceFingerprint: fingerprint,
			Operation:         "enroll-workflow-approver",
			OperationDigest:   Hash("dockpipe.binding-enrollment/v1:" + session),
			PolicyRevision:    a.desktopForward.Scope,
			Nonce:             nonce,
			IssuedAt:          now.UTC(),
			ExpiresAt:         now.UTC().Add(2 * time.Minute),
		}
		proof, err := contract.NewPendingMobileApproval(request)
		if err != nil {
			return nil, errAccessDenied
		}

		a.enrollment = &bindingEnrollment{
			request:    request,
			proof:      proof,
			session:    session,
			generation: a.generation,
		}
		return BindingEnrollmentReply{Challenge: &request}, nil
	case "finish":
		if pending == nil {
			return nil, errAccessDenied
		}
		accepted, err := pending.proof.Consume(now, true, key, input.Proof.Signature)
		if err != nil || !accepted {
			return nil, errAccessDenied
		}

		pending.verified = true

		select {
		case a.enrollmentReady <- struct{}{}:
		default:
		}
		return BindingEnrollmentReply{}, nil
	}
	return nil, errAccessDenied
}

func (b *Broker) enrollmentSessionCurrent(pending *bindingEnrollment) bool {
	record, ok := b.scopedSessions[pending.session]
	return ok && b.scopedSessionCurrent(record) && remoteidentity.Fingerprint(record.key) == pending.request.HostFingerprint
}

// ConfirmBindingEnrollment is a foreground owner operation. Never wait for
// human input while holding broker or security locks.
func (b *Broker) ConfirmBindingEnrollment(ctx context.Context, confirm func(context.Context, string) bool) error {
	a := b.security
	if a == nil || confirm == nil {
		return errAccessDenied
	}

	a.mutex.Lock()
	ready := a.enrollmentReady
	enabled := a.desktopForward.Enroll
	a.mutex.Unlock()
	if !enabled || ready == nil {
		return errAccessDenied
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ready:
	}

	a.mutex.Lock()
	pending := a.enrollment
	verified := pending != nil && pending.verified
	a.mutex.Unlock()
	if !verified {
		return errAccessDenied
	}

	payload, err := pending.request.SigningBytes(true)
	if err != nil {
		return errAccessDenied
	}

	deadline, cancel := context.WithDeadline(ctx, pending.request.ExpiresAt)
	defer cancel()
	accepted := deadline.Err() == nil && confirm(deadline, BindingComparisonCode(payload))

	b.mutex.Lock()
	defer b.mutex.Unlock()
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.enrollment != pending || !a.desktopForward.Enroll {
		return errAccessDenied
	}
	a.enrollment = nil
	if !accepted || deadline.Err() != nil || a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked ||
		a.generation != pending.generation || !a.now().Before(pending.request.ExpiresAt) || !b.enrollmentSessionCurrent(pending) {
		return errAccessDenied
	}

	a.desktopForward.Approver = pending.request.HostFingerprint
	a.desktopForward.BiometricKey = pending.request.DeviceFingerprint
	a.desktopForward.Enroll = false
	return nil
}
