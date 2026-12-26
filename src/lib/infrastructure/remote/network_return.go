package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"dockpipe/src/lib/infrastructure/osauth"
)

// Windows checks the process console and macOS checks the console owner.
// Linux resolves the owner's display on each sample, so pin that login too.
// Only the generation monitor samples after startup. It joins before renewal.
type networkLogin struct {
	platform DesktopSessionSnapshot
	id       string
}

func (login *networkLogin) Snapshot(ctx context.Context) (osauth.Snapshot, error) {
	snapshot, err := login.platform.Snapshot(ctx)
	if err != nil || ctx.Err() != nil {
		return osauth.Snapshot{}, errors.New("network login evidence unavailable")
	}

	if login.id != "" && snapshot.SessionID != login.id {
		return osauth.Snapshot{}, errors.New("network login changed")
	}
	if snapshot.LockKnown && snapshot.SleepKnown {
		login.id = snapshot.SessionID
	}

	return snapshot, nil
}

// A failed fence is permanent. Never reset it while an old stream can run.
func (session *networkSession) waitForLogin(ctx context.Context, login *networkLogin) error {
	fmt.Fprintln(os.Stderr, "Remote TCP network paused (os-session-unavailable). Waiting for verified local session.")
	for pause(ctx, 500*time.Millisecond) {
		session.checkSession = NewDesktopSessionFence(login).Check
		err := session.checkFences(ctx)
		if !errors.Is(err, errNetworkSessionUnavailable) {
			return err
		}
	}

	return ctx.Err()
}
