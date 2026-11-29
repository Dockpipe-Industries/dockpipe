//go:build !linux || (!amd64 && !arm64)

package terminalsession

import (
	"context"
	"errors"
	"testing"
)

func TestRestrictedTerminalFailsClosedWithoutPlatformProvider(t *testing.T) {
	provider, err := RestrictedProvider(context.Background(), RestrictedProfile{
		RuntimeRoot: t.TempDir(),
		Workspace:   t.TempDir(),
	})

	if provider != nil || !errors.Is(err, ErrRestrictedUnavailable) {
		t.Fatalf("expected no restricted provider, got provider=%t, error=%v", provider != nil, err)
	}
}
