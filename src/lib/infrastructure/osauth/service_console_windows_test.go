//go:build windows && (amd64 || arm64)

package osauth

import (
	"context"
	"testing"
)

func TestSessionZeroDelegatesToVerifiedConsoleAndSamplesIt(t *testing.T) {
	active := uint32(11)
	locked := false
	queried := 0
	service := &windowsPlatform{
		service: true,
		processSession: func(pid uint32, session *uint32) error {
			if pid != 77 {
				t.Fatalf("unexpected process %d", pid)
			}
			*session = 11
			return nil
		},
		activeConsole: func() uint32 { return active },
		consoleLock: func(id uint32) (bool, bool) {
			if id != 11 {
				t.Fatalf("sampled session %d", id)
			}
			queried++
			return locked, true
		},
	}
	ctx := context.Background()
	if err := service.Authenticate(ctx, 77); err == nil {
		t.Fatal("service accepted a request without its bound prompt")
	}
	queried = 0
	calls := 0
	bound := WithConsolePrompt(ctx, func(context.Context) error {
		calls++
		return nil
	})
	if err := service.Authenticate(bound, 77); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || queried != 2 || service.boundConsole.Load() != 11 {
		t.Fatalf("prompt calls=%d lock checks=%d bound=%d", calls, queried, service.boundConsole.Load())
	}
	locked = true
	sample, err := service.Snapshot(ctx)
	if err != nil || !sample.LockKnown || !sample.Locked {
		t.Fatalf("service ignored desktop lock: %+v, %v", sample, err)
	}
	active = 12
	sample, err = service.Snapshot(ctx)
	if err == nil || !sample.Locked || service.boundConsole.Load() != 0 {
		t.Fatal("console switch retained authority")
	}
	if err := service.Authenticate(bound, 77); err == nil || calls != 1 {
		t.Fatal("prompted a stale requester")
	}
}
