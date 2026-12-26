package managedenvironment

type DefinitionEntry struct {
	Scope      string         `json:"scope"`
	Path       string         `json:"path"`
	InstanceID string         `json:"instance_id,omitempty"`
	Runtime    *RuntimeStatus `json:"runtime,omitempty"`
	Definition *Definition    `json:"definition,omitempty"`
	Error      string         `json:"error,omitempty"`
	Reason     string         `json:"reason,omitempty"`
}

type RuntimeStatus struct {
	Services    []ComposeService `json:"services,omitempty"`
	Schema      string           `json:"schema"`
	InstanceID  string           `json:"instance_id,omitempty"`
	State       string           `json:"state"`
	Reason      string           `json:"reason,omitempty"`
	RunID       string           `json:"run_id,omitempty"`
	Workdir     string           `json:"workdir,omitempty"`
	ContainerID string           `json:"container_id,omitempty"`
}
