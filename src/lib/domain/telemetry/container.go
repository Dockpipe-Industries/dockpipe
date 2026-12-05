package telemetry

import "encoding/json"

// ContainerReadRequest selects one exact Docker object. The adapter,
// not the request, chooses the executable, endpoint, arguments and log tail.
type ContainerReadRequest struct {
	Action string `json:"action"`
	Kind   string `json:"kind"`
	Object string `json:"object"`
}

type ContainerReadResult struct {
	Schema  string          `json:"schema"`
	Action  string          `json:"action"`
	Kind    string          `json:"kind"`
	Object  string          `json:"object"`
	Inspect json.RawMessage `json:"inspect,omitempty"`
	Logs    string          `json:"logs,omitempty"`
}

type ContainerControlRequest struct {
	Action    string `json:"action"`
	Container string `json:"container"`
}

type ContainerControlResult struct {
	Schema    string `json:"schema"`
	Action    string `json:"action"`
	Container string `json:"container"`
}
