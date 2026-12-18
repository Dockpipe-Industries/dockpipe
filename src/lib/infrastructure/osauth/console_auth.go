package osauth

import (
	"context"
	"errors"
	"math"
)

// The interactive peer must remain on the same unlocked physical console
// across the entire prompt, including the last check before publication.
func authenticateConsole(ctx context.Context, session uint32, active func() uint32, lock func(uint32) (bool, bool), prompt func(context.Context) error) error {
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if session == 0 || session == math.MaxUint32 || session != active() {
			return errors.New("the active Windows console is required for Windows Hello")
		}
		locked, known := lock(session)
		if locked || !known || session != active() {
			return errors.New("unlock the active Windows desktop and try remote access again")
		}
		return ctx.Err()
	}
	if err := check(); err != nil {
		return err
	}
	if prompt == nil {
		return errors.New("the Windows Hello console helper is unavailable")
	}
	if err := prompt(ctx); err != nil {
		return err
	}
	return check()
}
