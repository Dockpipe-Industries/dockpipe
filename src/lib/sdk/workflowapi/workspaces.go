package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

// LocalWorkspace is the canonical root selected when the service started.
type LocalWorkspace struct {
	Root string `json:"root"`
}

// PairedWorkspaceTarget identifies a worker generation and its granted roots.
// Use the exact target and a root ID when preparing a paired operation.
type PairedWorkspaceTarget struct {
	Target contract.FeatureTarget `json:"target"`
	Roots  []contract.FeatureRoot `json:"roots"`
}

func (client *Client) LocalWorkspace(ctx context.Context) (LocalWorkspace, error) {
	var workspace LocalWorkspace
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workspace.current", struct{}{}, &workspace)
	return workspace, err
}

func (client *Client) PairedWorkspaces(ctx context.Context) ([]PairedWorkspaceTarget, error) {
	var workspaces []PairedWorkspaceTarget
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workspace.paired", struct{}{}, &workspaces)
	return workspaces, err
}
