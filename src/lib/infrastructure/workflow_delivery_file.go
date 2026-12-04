package infrastructure

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
)

// Open and pin each directory before looking up its child. Identity checks
// prevent replacement of a checked component from redirecting the read.
func readDeliveryWorkflowFile(root *os.Root, path string, limit int) ([]byte, error) {
	relative, err := filepath.Rel(root.Name(), path)
	if err != nil || !contract.SafeBundlePath(filepath.ToSlash(relative)) {
		return nil, fmt.Errorf("reviewed source cannot be sent in a delivery bundle")
	}
	parts := strings.Split(filepath.ToSlash(relative), "/")
	for _, part := range parts[:len(parts)-1] {
		before, err := root.Lstat(part)
		if err != nil {
			return nil, err
		}
		if !before.IsDir() {
			return nil, fmt.Errorf("delivery source component %q must be a directory", part)
		}
		child, err := root.OpenRoot(part)
		if err != nil {
			return nil, err
		}
		defer child.Close()
		after, err := child.Stat(".")
		if err != nil || !os.SameFile(before, after) {
			return nil, fmt.Errorf("delivery source directory %q changed while opening", part)
		}
		root = child
	}

	return readReviewedFileRelative(root, parts[len(parts)-1], limit, root.Lstat)
}
