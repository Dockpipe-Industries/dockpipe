//go:build linux || darwin

package mcpbundle

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func openRegular(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, fmt.Errorf("MCPB input must be a regular file: %s", path)
	}
	return file, nil
}

func openRegularInRoot(root *os.Root, name string) (*os.File, error) {
	// Root.OpenFile can resolve links within the root. Check the leaf
	// before opening and confirm that the descriptor still names that file.
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("MCPB input must be a regular file")
	}

	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = file.Close()
		return nil, errors.New("MCPB input changed while opening")
	}
	return file, nil
}
