package remote

// MonitoringRequest can bind observation to the machine selected from a scoped
// catalog. A node-only request selects the current enrollment by name.
type MonitoringRequest struct {
	Node        string `json:"node"`
	Fingerprint string `json:"fingerprint,omitempty"`
}
