package workflowapi

import (
	"context"
	"net/http"
)

// Scope describes the serving process's current workflow paths.
type Scope struct {
	Kind         string `json:"kind"`
	Name         string `json:"name,omitempty"`
	Scope        string `json:"scope"`
	Root         string `json:"root"`
	DockpipeBin  string `json:"dockpipe_bin,omitempty"`
	SourceRoot   string `json:"source_root,omitempty"`
	ArtifactRoot string `json:"artifact_root,omitempty"`
	EventLog     string `json:"event_log,omitempty"`
	EventIndex   string `json:"event_index,omitempty"`
	OutputRoot   string `json:"output_root,omitempty"`
	StateRoot    string `json:"state_root,omitempty"`
	Workdir      string `json:"workdir"`
}

// ScopePathRequest selects a current scope or a named workflow's artifact
// scope. Path is an optional slash-separated suffix relative to that scope.
type ScopePathRequest struct {
	Scope    string `json:"scope,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Path     string `json:"path,omitempty"`
}

type ScopePath struct {
	Path string `json:"path"`
}

func (client *Client) CurrentScope(ctx context.Context) (Scope, error) {
	var scope Scope
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.scope.current", struct{}{}, &scope)
	return scope, err
}

func (client *Client) ResolveScopePath(ctx context.Context, request ScopePathRequest) (ScopePath, error) {
	var path ScopePath
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.scope.path", request, &path)
	return path, err
}
