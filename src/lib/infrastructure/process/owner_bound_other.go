//go:build !linux && !darwin

package process

import "os/exec"

// RunOwnerBound uses the platform's existing process custody. Windows closes
// the kill-on-close job when the owning CLI exits.
func RunOwnerBound(command *exec.Cmd) error {
	return Run(command)
}
