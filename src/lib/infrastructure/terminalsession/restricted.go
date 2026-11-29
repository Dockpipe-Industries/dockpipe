package terminalsession

import (
	"errors"
	"path/filepath"
	"strings"
)

var ErrRestrictedUnavailable = errors.New("verified restricted terminal is unavailable on this worker")

// RestrictedProfile is worker-owned configuration. RuntimeRoot is a curated
// shell filesystem. Workspace is the only host data directory mounted into it.
type RestrictedProfile struct {
	RuntimeRoot string
	Workspace   string
	Writable    bool
}

func (profile RestrictedProfile) Validate() error {
	for _, path := range []string{profile.RuntimeRoot, profile.Workspace} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || strings.ContainsRune(path, 0) {
			return errors.New("restricted terminal needs explicit, clean runtime and workspace directory paths")
		}
	}
	if pathContains(profile.RuntimeRoot, profile.Workspace) || pathContains(profile.Workspace, profile.RuntimeRoot) {
		return errors.New("restricted terminal runtime and workspace directories cannot overlap")
	}
	return nil
}

func pathContains(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
