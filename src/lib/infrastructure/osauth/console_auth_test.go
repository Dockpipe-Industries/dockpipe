package osauth

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestConsoleAuthenticationRequiresContinuousInteractiveSession(t *testing.T) {
	const console = uint32(7)
	for _, test := range []struct {
		name     string
		active   uint32
		blocked  bool
		unknown  bool
		after    string
		prompted bool
		allowed  bool
	}{
		{name: "owner unlock", active: console, prompted: true, allowed: true},
		{name: "session zero", active: 0},
		{name: "no console", active: math.MaxUint32},
		{name: "different desktop", active: 4},
		{name: "locked", active: console, blocked: true},
		{name: "no lock evidence", active: console, unknown: true},
		{name: "Hello denied", active: console, after: "denied", prompted: true},
		{name: "switch during prompt", active: console, after: "switch", prompted: true},
		{name: "lock during prompt", active: console, after: "lock", prompted: true},
		{name: "query lost during prompt", active: console, after: "unknown", prompted: true},
		{name: "cancel during prompt", active: console, after: "cancel", prompted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			active := test.active
			locked, known := test.blocked, !test.unknown
			prompted := false
			lock := func(id uint32) (bool, bool) {
				if id != console {
					t.Fatalf("queried session %d instead of operator desktop", id)
				}
				return locked, known
			}
			prompt := func(context.Context) error {
				prompted = true
				switch test.after {
				case "denied":
					return errors.New("verification refused")
				case "switch":
					active++
				case "lock":
					locked = true
				case "unknown":
					known = false
				case "cancel":
					cancel()
				}
				return nil
			}
			err := authenticateConsole(ctx, console, func() uint32 { return active }, lock, prompt)
			if (err == nil) != test.allowed || prompted != test.prompted {
				t.Fatalf("prompted=%v, result=%v", prompted, err)
			}
		})
	}
}

func TestNoInteractivePromptCannotAuthorize(t *testing.T) {
	active := func() uint32 { return 1 }
	lock := func(uint32) (bool, bool) { return false, true }
	if err := authenticateConsole(context.Background(), 1, active, lock, nil); err == nil {
		t.Fatal("unlocked desktop alone authorized access")
	}
}
