package remote

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishBrokerBackupPath(parent *os.File, source, destination string) error {
	fd := int(parent.Fd())
	err := unix.Renameat2(fd, source, fd, destination, unix.RENAME_NOREPLACE)
	if err != nil {
		return &os.LinkError{Op: "publish backup path", Old: source, New: destination, Err: err}
	}
	return nil
}
