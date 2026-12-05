package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/workspacegit"
)

type GitRequest = workspacegit.WorkspaceGitRequest
type GitSnapshot = workspacegit.WorkspaceGitSnapshot

type RemoteGitRequest struct {
	Target  contract.FeatureTarget `json:"target"`
	Root    string                 `json:"root"`
	Request GitRequest             `json:"request"`
}

func (client *Client) GitRead(ctx context.Context, request GitRequest) (*GitSnapshot, error) {
	return client.gitCapability(ctx, "read", request)
}

func (client *Client) GitWrite(ctx context.Context, request GitRequest) (*GitSnapshot, error) {
	return client.gitCapability(ctx, "write", request)
}

func (client *Client) GitPublish(ctx context.Context, request GitRequest) (*GitSnapshot, error) {
	return client.gitCapability(ctx, "publish", request)
}

func (client *Client) gitCapability(ctx context.Context, scope string, request GitRequest) (*GitSnapshot, error) {
	var snapshot GitSnapshot
	if err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.git."+scope, request, &snapshot); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (client *Client) PrepareRemoteGit(ctx context.Context, input RemoteGitRequest) (contract.FeatureRequest, error) {
	var request contract.FeatureRequest
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.git.remote.prepare", input, &request)
	return request, err
}

func (client *Client) SubmitRemoteFeature(ctx context.Context, input contract.FeatureRequest) (contract.FeatureOperation, error) {
	return client.remoteFeature(ctx, "submit", input)
}

func (client *Client) RemoteFeatureStatus(ctx context.Context, input contract.FeatureRequest) (contract.FeatureOperation, error) {
	return client.remoteFeature(ctx, "status", input)
}

func (client *Client) CancelRemoteFeature(ctx context.Context, input contract.FeatureRequest) (contract.FeatureOperation, error) {
	return client.remoteFeature(ctx, "cancel", input)
}

func (client *Client) remoteFeature(ctx context.Context, operation string, input contract.FeatureRequest) (contract.FeatureOperation, error) {
	var response contract.FeatureOperation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote."+operation, input, &response)
	return response, err
}
