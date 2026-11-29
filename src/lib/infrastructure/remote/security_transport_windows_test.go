package remote

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure/osauth"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestWindowsSecurityPipeWithFixtureAuthority(t *testing.T) {
	identity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	broker := &Broker{state: BrokerState{Identity: &identity}}
	directory := privateTestDirectory(t)
	platform := &securityFixturePlatform{
		directory: directory,
		snapshot:  osauth.Snapshot{IdleKnown: true, LockKnown: true, SleepKnown: true},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := WritePrivate(filepath.Join(directory, "authority-pipe.json"), operatorSecurityPipeAddress{ID: "invalid"}); err != nil {
		t.Fatal(err)
	}
	if _, err := dialOperatorSecurity(ctx, directory); err == nil || err.Error() != "invalid remote security pipe address" {
		t.Fatalf("invalid pipe address was not rejected: %v", err)
	}

	stop, err := broker.startOperatorSecurityAt(ctx, platform, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if duplicate, err := broker.startOperatorSecurityAt(ctx, platform, directory); err == nil {
		duplicate()
		t.Fatal("a second authority took ownership of the Windows pipe")
	}

	status, err := callSecurityAt(ctx, directory, SecurityRequest{Action: "status"})
	if err != nil || status.Status == nil || !status.Status.Locked {
		t.Fatalf("Windows authority did not start locked: %+v, %v", status, err)
	}
	sign := SecurityRequest{
		Action: "sign", Audience: identity.PublicKey, Path: "/v1/nodes", Digest: bodyDigest([]byte("null")),
	}
	if _, err := callSecurityAt(ctx, directory, sign); !errors.Is(err, ErrOperatorLocked) {
		t.Fatalf("expected locked proof denial, got %v", err)
	}

	if _, err := callSecurityAt(ctx, directory, SecurityRequest{Action: "unlock"}); err != nil {
		t.Fatal(err)
	}
	proof, err := callSecurityAt(ctx, directory, sign)
	if err != nil || proof.Proof == nil {
		t.Fatalf("Windows pipe did not return the scoped proof: %+v, %v", proof, err)
	}
	if _, err := callSecurityAt(ctx, directory, SecurityRequest{Action: "lock"}); err != nil {
		t.Fatal(err)
	}
	if _, err := callSecurityAt(ctx, directory, sign); !errors.Is(err, ErrOperatorLocked) {
		t.Fatalf("locking did not revoke proof access: %v", err)
	}
}
