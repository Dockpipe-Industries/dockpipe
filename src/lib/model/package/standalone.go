package packagemodel

// StandaloneSpec describes one self-contained executable in a workflow archive.
type StandaloneSpec struct {
	Schema     int                        `yaml:"schema"`
	Executable string                     `yaml:"executable"`
	SHA256     string                     `yaml:"sha256"`
	Entries    map[string]StandaloneEntry `yaml:"entries,omitempty"`
}

// StandaloneEntry exposes a fixed argument vector followed by the operator's config path.
type StandaloneEntry struct {
	Surface     string   `yaml:"surface,omitempty" json:"surface,omitempty"`
	Args        []string `yaml:"args" json:"args"`
	Permissions []string `yaml:"permissions" json:"permissions"`
}
