package workflowapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/workspacefiles"
)

type PairedWorkspaceFile struct {
	Target contract.FeatureTarget
	Root   string
	Path   string
}

func (client *Client) StatRemoteWorkspaceFile(ctx context.Context, file PairedWorkspaceFile) (FileResult, error) {
	request := FileRequest{Schema: workspacefiles.Schema, Action: "stat", Path: file.Path}
	result, err := client.readRemoteWorkspaceFile(ctx, file, request)
	if err != nil {
		return FileResult{}, err
	}
	if !validWorkspaceFileMetadata(file.Path, result) {
		return FileResult{}, &APIError{Status: http.StatusBadGateway, Message: "invalid paired file metadata"}
	}
	return result, nil
}

func (client *Client) ReadRemoteWorkspaceFileChunk(ctx context.Context, file PairedWorkspaceFile, revision string, offset int) (FileResult, error) {
	request := FileRequest{Schema: workspacefiles.Schema, Action: "read-chunk", Path: file.Path, Revision: revision, Offset: offset}
	result, err := client.readRemoteWorkspaceFile(ctx, file, request)
	if err != nil {
		return FileResult{}, err
	}
	if !validWorkspaceFileChunk(file.Path, revision, offset, result) {
		return FileResult{}, &APIError{Status: http.StatusBadGateway, Message: "invalid paired file chunk"}
	}
	return result, nil
}

// DownloadRemoteWorkspaceFile reads a single revision through the paired worker
// and verifies the assembled bytes. If the file changes, no partial bytes are returned.
func (client *Client) DownloadRemoteWorkspaceFile(ctx context.Context, file PairedWorkspaceFile) ([]byte, error) {
	stat, err := client.StatRemoteWorkspaceFile(ctx, file)
	if err != nil {
		return nil, err
	}
	return downloadWorkspaceFile(file.Path, stat, func(revision string, offset int) (FileResult, error) {
		return client.ReadRemoteWorkspaceFileChunk(ctx, file, revision, offset)
	})
}

// PrepareRemoteFilePatch captures the exact byte edits without submitting them.
// Retain the returned request for submission and status lookup.
func (client *Client) PrepareRemoteFilePatch(ctx context.Context, file PairedWorkspaceFile, revision string, patches []FilePatch) (contract.FeatureRequest, error) {
	request := FileRequest{Schema: workspacefiles.Schema, Action: "patch", Path: file.Path, Revision: revision, Patches: patches}
	return client.PrepareRemoteFile(ctx, RemoteFileRequest{Target: file.Target, Root: file.Root, Request: request})
}

func (client *Client) readRemoteWorkspaceFile(ctx context.Context, file PairedWorkspaceFile, request FileRequest) (FileResult, error) {
	prepared, err := client.PrepareRemoteFile(ctx, RemoteFileRequest{Target: file.Target, Root: file.Root, Request: request})
	if err != nil {
		return FileResult{}, err
	}
	var admitted FileRequest
	if prepared.Validate() != nil || prepared.Target != file.Target || prepared.Root != file.Root ||
		prepared.Action != "files."+request.Action || json.Unmarshal(prepared.Payload, &admitted) != nil ||
		admitted.Validate() != nil || admitted.Action != request.Action || admitted.Path != request.Path ||
		admitted.Revision != request.Revision || admitted.Offset != request.Offset || admitted.Limit != request.Limit ||
		!sameFileSearch(admitted.Search, request.Search) {
		return FileResult{}, &APIError{Status: http.StatusBadGateway, Message: "invalid prepared paired file read"}
	}

	ctx, cancel := context.WithDeadline(ctx, prepared.Deadline)
	defer cancel()
	operation, err := client.SubmitRemoteFeature(ctx, prepared)
	if err != nil {
		return FileResult{}, err
	}

	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		if operation.Request.Reference() != prepared.Reference() || operation.Request.Root != prepared.Root ||
			operation.Request.Action != prepared.Action {
			return FileResult{}, &APIError{Status: http.StatusBadGateway, Message: "paired file read returned a different operation"}
		}
		if operation.Result != nil {
			return remoteWorkspaceFileResult(operation, file.Path)
		}
		if operation.Status != "queued" && operation.Status != "running" {
			return FileResult{}, &APIError{Status: http.StatusBadGateway, Message: "paired file read ended without a result"}
		}

		select {
		case <-ctx.Done():
			return FileResult{}, ctx.Err()
		case <-poll.C:
		}
		operation, err = client.RemoteFeatureStatus(ctx, prepared)
		if err != nil {
			return FileResult{}, err
		}
	}
}

func remoteWorkspaceFileResult(operation contract.FeatureOperation, path string) (FileResult, error) {
	if operation.Status != "success" || operation.Result.Status != "success" {
		message := operation.Result.Error
		if message == "" {
			message = "paired file read did not complete"
		}
		status := http.StatusUnprocessableEntity
		if message == workspacefiles.ErrChanged.Error() {
			status = http.StatusConflict
		} else if message == workspacefiles.ErrInvalidRequest.Error() {
			status = http.StatusBadRequest
		}
		return FileResult{}, &APIError{Status: status, Message: message}
	}

	var result FileResult
	if err := json.Unmarshal(operation.Result.Payload, &result); err != nil ||
		result.Schema != workspacefiles.Schema || result.Path != path {
		return FileResult{}, &APIError{Status: http.StatusBadGateway, Message: "invalid paired file read result"}
	}
	return result, nil
}
