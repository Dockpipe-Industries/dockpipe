package network

import (
	"context"
	"errors"

	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func (session *Session) BindingReviewerFingerprint() string {
	if session.expired() || session.client.Identity == nil {
		return ""
	}
	return remoteidentity.Fingerprint(session.client.Identity.PublicKey)
}

func (session *Session) BindingReview(ctx context.Context) (*remote.BindingReview, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	review, err := session.client.ReadBindingReview(ctx)
	if session.expired() {
		return nil, ErrSessionExpired
	}
	if err != nil {
		return nil, errors.New("no current workflow review is available to this device")
	}
	return &review, nil
}

func (session *Session) DecideBinding(ctx context.Context, digest string, approve bool) error {
	review, err := session.BindingReview(ctx)
	if err != nil || digest != review.Digest() || session.expired() {
		return errors.New("this workflow review changed or expired")
	}

	decision := remote.BindingDecision{Digest: digest, Decision: "deny"}
	if approve {
		decision.Decision = "approve"
	}
	if err := session.client.Call(ctx, remote.BindingDecisionPath, decision, nil); err != nil {
		return errors.New("decision unconfirmed, check the desktop before trying again")
	}
	return nil
}
