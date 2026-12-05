package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/workspacefiles"
)

type FileRequest = workspacefiles.Request
type FileResult = workspacefiles.Result
type FilePatch = workspacefiles.BytePatch

type RemoteFileRequest struct {
	Target  contract.FeatureTarget `json:"target"`
	Root    string                 `json:"root"`
	Request FileRequest            `json:"request"`
}

func (client *Client) FilesRead(ctx context.Context, input FileRequest) (FileResult, error) {
	var result FileResult
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.files.read", input, &result)
	return result, err
}

func (client *Client) FilesWrite(ctx context.Context, input FileRequest) (FileResult, error) {
	var result FileResult
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.files.write", input, &result)
	return result, err
}

func (client *Client) PatchWorkspaceFile(ctx context.Context, path, revision string, patches []FilePatch) (FileResult, error) {
	return client.FilesWrite(ctx, FileRequest{Schema: workspacefiles.Schema, Action: "patch", Path: path, Revision: revision, Patches: patches})
}

func (client *Client) PrepareRemoteFile(ctx context.Context, input RemoteFileRequest) (contract.FeatureRequest, error) {
	var prepared contract.FeatureRequest
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.files.remote.prepare", input, &prepared)
	return prepared, err
}
