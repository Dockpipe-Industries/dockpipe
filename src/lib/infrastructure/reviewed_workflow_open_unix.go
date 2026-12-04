//go:build unix

package infrastructure

import (
	"os"
	"syscall"
)

func openReviewedWorkflowFile(root *os.Root, name string) (*os.File, error) {
	// The pathname may change after Stat. Opening nonblocking keeps the
	// descriptor checks reachable even if the replacement is a FIFO.
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
