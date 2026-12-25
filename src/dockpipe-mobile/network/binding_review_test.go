package network

import (
	"errors"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestBindingReviewExpiredSession(t *testing.T) {
	key, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	session := Session{client: &remote.Client{Identity: &key}, expiresAt: time.Now().Add(time.Minute)}
	if session.BindingReviewerFingerprint() != remoteidentity.Fingerprint(key.PublicKey) {
		t.Fatal("review fingerprint did not identify the scoped client")
	}

	session.expiresAt = time.Now().Add(-time.Second)
	if session.EnrollmentAvailable(t.Context()) {
		t.Fatal("offered enrollment to expired session")
	}
	proof := &remote.BindingProof{PublicKey: make([]byte, 65)}
	if _, err := session.BeginEnrollment(t.Context(), proof); err == nil {
		t.Fatal("issued enrollment to expired session")
	}
	if session.FinishEnrollment(t.Context(), proof) == nil {
		t.Fatal("enrolled expired session")
	}

	if session.BindingReviewerFingerprint() != "" {
		t.Fatal("retained expired reviewer")
	}
	if review, err := session.BindingReview(t.Context()); review != nil || !errors.Is(err, ErrSessionExpired) {
		t.Fatal("expired session received a review")
	}
	if session.DecideBinding(t.Context(), remote.Hash("review"), true, nil) == nil {
		t.Fatal("expired session submitted a decision")
	}
}
