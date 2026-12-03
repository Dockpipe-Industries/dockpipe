package workflowapi

import (
	"context"
	"net/http"
)

type RemoteArtifact struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

type RemoteArtifactRequest struct {
	ID     string `json:"id" jsonschema:"DockPipe workflow run ID"`
	Path   string `json:"path" jsonschema:"Exact path returned by the artifact list"`
	Offset int    `json:"offset,omitempty" jsonschema:"Byte offset, starting at zero"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum bytes to return, up to 262144"`
}

type RemoteArtifactChunk struct {
	Path       string `json:"path"`
	Offset     int    `json:"offset"`
	NextOffset int    `json:"next_offset"`
	Done       bool   `json:"done"`
	Data       []byte `json:"data"`
}

func (client *Client) RemoteWorkflowArtifacts(ctx context.Context, input RemoteJobReference) ([]RemoteArtifact, error) {
	var list []RemoteArtifact
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.artifacts.list", input, &list)
	return list, err
}

func (client *Client) ReadRemoteWorkflowArtifact(ctx context.Context, input RemoteArtifactRequest) (RemoteArtifactChunk, error) {
	var chunk RemoteArtifactChunk
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.workflow.artifacts.read", input, &chunk)
	return chunk, err
}

func (client *Client) RunArtifacts(ctx context.Context, id string) ([]RemoteArtifact, error) {
	var list []RemoteArtifact
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.run.artifacts.list", RemoteJobReference{ID: id}, &list)
	return list, err
}

func (client *Client) ReadRunArtifact(ctx context.Context, input RemoteArtifactRequest) (RemoteArtifactChunk, error) {
	var chunk RemoteArtifactChunk
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.run.artifacts.read", input, &chunk)
	return chunk, err
}
