//go:build linux || darwin

package process

import (
	"errors"
	"os"
	"os/exec"
)

// The parent holds the pipe writer without passing it to the provider. The
// watcher shares the provider group and kills it when the parent exits before
// ordinary process cleanup. It closes its standard output and error so it
// cannot delay the command's normal Wait.
const ownerBoundCommand = `
(
	IFS= read -r unused <&3 || kill -KILL "-$$"
) </dev/null >/dev/null 2>&1 &
exec 3<&-
exec "$@"
`

// RunOwnerBound runs a resolver whose work must stop with the calling CLI.
func RunOwnerBound(command *exec.Cmd) error {
	if command.Err != nil {
		return command.Err
	}
	if len(command.Args) == 0 || len(command.ExtraFiles) != 0 {
		return errors.New("owner-bound resolver requires a command without extra files")
	}
	lease, owner, err := os.Pipe()
	if err != nil {
		return err
	}
	defer lease.Close()
	defer owner.Close()

	arguments := []string{"/bin/sh", "-c", ownerBoundCommand, "dockpipe-owner-bound", command.Path}
	command.Args = append(arguments, command.Args[1:]...)
	command.Path = "/bin/sh"
	command.ExtraFiles = []*os.File{lease}
	return Run(command)
}
