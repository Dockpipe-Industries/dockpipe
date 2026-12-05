//go:build unix

package infrastructure

import (
	"os"
	"syscall"
)

func openScopedSessionInventory(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY, 0)
}

func openScopedSessionRecord(root *os.Root, name string) (*os.File, error) {
	// A path replaced after Lstat must reach the descriptor check without blocking.
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
