//go:build linux || darwin

package process

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// RunNestedGracefully signals a nested supervisor before a bounded hard stop.
// The supervisor can then stop children that it placed in other process groups.
func RunNestedGracefully(command *exec.Cmd) error {
	if command.Cancel == nil || command.WaitDelay <= 0 {
		return errors.New("graceful process cancellation requires a context and wait delay")
	}
	cancel := func() error {
		err := command.Process.Signal(syscall.SIGTERM)
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	if inheritedTree() {
		command.Cancel = cancel
		return command.Run()
	}
	return runInOwnedGroup(command, func() {}, cancel)
}
