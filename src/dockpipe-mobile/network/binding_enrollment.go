package network

import (
	"context"
	"errors"

	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

var errEnrollment = errors.New("workflow approval setup unavailable or expired")

func (session *Session) enrollment(ctx context.Context, action string, proof *remote.BindingProof) (remote.BindingEnrollmentReply, error) {
	var reply remote.BindingEnrollmentReply
	if session.expired() {
		return reply, ErrSessionExpired
	}

	request := remote.BindingEnrollmentRequest{Action: action, Proof: proof}
	if err := session.client.Call(ctx, remote.BindingEnrollmentPath, request, &reply); err != nil || session.expired() {
		return remote.BindingEnrollmentReply{}, errEnrollment
	}
	return reply, nil
}

func (session *Session) EnrollmentAvailable(ctx context.Context) bool {
	reply, err := session.enrollment(ctx, "available", nil)
	return err == nil && reply.Available
}

func (session *Session) BeginEnrollment(ctx context.Context, proof *remote.BindingProof) ([]byte, error) {
	if proof == nil || len(proof.PublicKey) != 65 || len(proof.Signature) != 0 {
		return nil, errEnrollment
	}
	reply, err := session.enrollment(ctx, "begin", proof)
	request := reply.Challenge
	if err != nil || request == nil || request.Operation != "enroll-workflow-approver" ||
		request.BrokerFingerprint != remoteidentity.Fingerprint(session.client.BrokerKey) ||
		request.HostFingerprint != session.BindingReviewerFingerprint() ||
		request.DeviceFingerprint != remote.Hash(string(proof.PublicKey)) {
		return nil, errEnrollment
	}
	return request.SigningBytes(true)
}

func (session *Session) FinishEnrollment(ctx context.Context, proof *remote.BindingProof) error {
	_, err := session.enrollment(ctx, "finish", proof)
	return err
}
