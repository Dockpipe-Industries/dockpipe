package filepublication

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

var ErrRenameNewUnsupported = errors.New("atomic directory publication is unavailable on this platform")

// SupportsRenameNew reports whether this build provides an atomic no-replace rename.
func SupportsRenameNew() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
		return true
	default:
		return false
	}
}

// RenameNewAt atomically publishes a sibling entry inside a pinned directory.
// An existing destination is never replaced.
func RenameNewAt(directory *os.File, source, destination string) error {
	for _, name := range []string{source, destination} {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
			return errors.New("atomic publication requires sibling names")
		}
	}
	if err := renameNewAt(directory, source, destination); err != nil {
		return &os.LinkError{Op: "publish path", Old: source, New: destination, Err: err}
	}
	return nil
}
