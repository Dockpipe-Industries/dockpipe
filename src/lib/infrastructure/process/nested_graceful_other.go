//go:build !linux && !darwin

package process

import "os/exec"

// RunNestedGracefully retains the platform's existing command-tree custody.
func RunNestedGracefully(command *exec.Cmd) error {
	return RunNested(command)
}
