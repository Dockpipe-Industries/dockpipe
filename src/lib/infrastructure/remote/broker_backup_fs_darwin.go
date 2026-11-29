package remote

import (
	"os"

	"golang.org/x/sys/unix"
)

func publishBrokerBackupPath(parent *os.File, source, destination string) error {
	fd := int(parent.Fd())
	err := unix.RenameatxNp(fd, source, fd, destination, unix.RENAME_EXCL)
	if err != nil {
		return &os.LinkError{Op: "publish backup path", Old: source, New: destination, Err: err}
	}
	return nil
}
