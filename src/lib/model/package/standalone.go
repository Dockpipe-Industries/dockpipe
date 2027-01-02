package packagemodel

// StandaloneSpec describes one self-contained executable in a workflow archive.
type StandaloneSpec struct {
	Schema     int                        `yaml:"schema"`
	Executable string                     `yaml:"executable"`
	SHA256     string                     `yaml:"sha256"`
	Entries    map[string]StandaloneEntry `yaml:"entries,omitempty"`
}

// StandaloneSurface identifies the host contract requested by a package entry.
// The empty wire value is the legacy default and resolves to the CLI.
type StandaloneSurface string

const (
	SurfaceDefault     StandaloneSurface = ""
	SurfaceCLI         StandaloneSurface = "cli"
	SurfaceNative      StandaloneSurface = "native"
	SurfaceWeb         StandaloneSurface = "web"
	SurfaceWASM        StandaloneSurface = "wasm"
	SurfaceQtResultsV1 StandaloneSurface = "qt-results-v1"
)

// Valid rejects unrecognized external values before host dispatch.
func (surface StandaloneSurface) Valid() bool {
	switch surface {
	case SurfaceDefault, SurfaceCLI, SurfaceNative, SurfaceWeb, SurfaceWASM, SurfaceQtResultsV1:
		return true
	default:
		return false
	}
}

// Resolved preserves explicit surfaces and supplies the legacy default.
func (surface StandaloneSurface) Resolved() StandaloneSurface {
	if surface == SurfaceDefault {
		return SurfaceCLI
	}

	return surface
}

// StandaloneEntry exposes a fixed argument vector followed by the operator's config path.
type StandaloneEntry struct {
	Surface     StandaloneSurface `yaml:"surface,omitempty" json:"surface,omitempty"`
	Args        []string          `yaml:"args" json:"args"`
	Permissions []string          `yaml:"permissions" json:"permissions"`
}
