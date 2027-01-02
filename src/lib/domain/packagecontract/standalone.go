package packagecontract

import (
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

var standaloneName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func ValidStandaloneName(name string) bool {
	return standaloneName.MatchString(name) && !strings.Contains(name, "..")
}

func validateStandalone(m *PackageManifest) error {
	spec := m.Standalone
	if spec == nil {
		return nil
	}

	if spec.Schema != 1 || m.Kind != "workflow" || !ValidStandaloneName(m.Name) {
		return fmt.Errorf("standalone requires schema 1 and a named workflow package")
	}

	if !fs.ValidPath(spec.Executable) || !strings.HasPrefix(spec.Executable, "assets/") ||
		strings.ContainsAny(spec.Executable, "\\:\x00") || strings.Contains(spec.Executable, "..") {
		return fmt.Errorf("standalone.executable must be a relative file under assets/")
	}

	if digest, err := hex.DecodeString(spec.SHA256); err != nil || len(digest) != 32 {
		return fmt.Errorf("standalone.sha256 requires a SHA-256 digest")
	}

	for name, entry := range spec.Entries {
		switch entry.Surface {
		case "", "cli", "native", "web", "wasm", "qt-results-v1":
		default:
			return fmt.Errorf("unsupported standalone surface %q", entry.Surface)
		}

		if !ValidStandaloneName(name) || !slices.Contains(entry.Permissions, "host-exec") {
			return fmt.Errorf("standalone entry %q requires a valid name and host-exec permission", name)
		}

		for _, permission := range entry.Permissions {
			if !ValidStandaloneName(permission) {
				return fmt.Errorf("invalid standalone permission %q", permission)
			}
		}
	}

	return nil
}
