//go:build linux || darwin

package remote

import (
	"os"

	"golang.org/x/sys/unix"
)

func openBrokerBackupInput(path string) (*os.File, error) {
	descriptor, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open backup input", Path: path, Err: err}
	}
	return os.NewFile(uintptr(descriptor), path), nil
}
