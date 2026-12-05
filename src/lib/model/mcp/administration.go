package mcpmodel

type ProjectValidation struct {
	Schema            string `json:"schema"`
	Valid             bool   `json:"valid"`
	ConfiguredServers int    `json:"configured_servers"`
	ServersStarted    bool   `json:"servers_started"`
}

type RegistrySearch struct {
	Search string `json:"search,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type RegistryServer struct {
	Name string `json:"name"`
}

type RegistryVersion struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

type BundleInspectRequest struct {
	Path         string `json:"path"`
	SHA256       string `json:"sha256"`
	Platform     string `json:"platform"`
	Architecture string `json:"architecture"`
}

type BundleInspection struct {
	WorkspaceRoot       string   `json:"workspace_root,omitempty"`
	ConfigurationDigest string   `json:"configuration_sha256,omitempty"`
	Schema              string   `json:"schema"`
	SHA256              string   `json:"sha256"`
	Name                string   `json:"name"`
	Version             string   `json:"version"`
	Platform            string   `json:"platform"`
	Architecture        string   `json:"architecture"`
	EntryPoint          string   `json:"entry_point"`
	Arguments           []string `json:"arguments"`
	Files               int      `json:"files"`
	ExpandedBytes       uint64   `json:"expanded_bytes"`
	Executed            bool     `json:"executed"`
}
