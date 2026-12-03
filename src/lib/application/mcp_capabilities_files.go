package application

import (
	"context"
	"errors"
	"net/http"
	"os"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/nativeinvocation"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/workspacefiles"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPFiles(registry workflowapi.Capabilities, root, grant string) error {
	description := "List directories, read files, or use stat, read-chunk and find with an exact file revision."
	if grant == "files.write" {
		description = "Apply revision-checked file changes. Use patch with ordered byte ranges for edits to an existing file."
	}
	return workflowapi.Register(registry, "dockpipe."+grant, description,
		func(ctx context.Context, request workspacefiles.Request) (workspacefiles.Result, error) {
			if "files."+contract.FeatureAccess("files."+request.Action) != grant {
				return workspacefiles.Result{}, deniedMCPAction()
			}
			result, err := runMCPWorkspaceFile(ctx, root, request)
			if errors.Is(err, workspacefiles.ErrReconcile) {
				return workspacefiles.Result{}, &api.APIError{Status: http.StatusConflict, Message: workspacefiles.ErrReconcile.Error()}
			}
			if (request.Action == "read-chunk" || request.Action == "patch" || request.Action == "find") && errors.Is(err, workspacefiles.ErrInvalidRequest) {
				return workspacefiles.Result{}, &api.APIError{Status: http.StatusBadRequest, Message: workspacefiles.ErrInvalidRequest.Error()}
			}
			if errors.Is(err, workspacefiles.ErrNotText) {
				return workspacefiles.Result{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
			}
			if errors.Is(err, workspacefiles.ErrChanged) || errors.Is(err, os.ErrExist) {
				return workspacefiles.Result{}, &api.APIError{Status: http.StatusConflict, Message: workspacefiles.ErrChanged.Error()}
			}
			return result, err
		})
}

func runMCPWorkspaceFile(ctx context.Context, root string, request workspacefiles.Request) (workspacefiles.Result, error) {
	target, identity := nativeinvocation.Local()
	service, err := workspacefiles.New(root, target, identity, nil)
	if err != nil {
		return workspacefiles.Result{}, err
	}
	defer service.Close()
	request.Schema = workspacefiles.Schema
	return service.Run(ctx, request)
}

func prepareMCPRemoteFile(client *remote.Client, ctx context.Context, input api.RemoteFileRequest) (contract.FeatureRequest, error) {
	input.Request.Schema = workspacefiles.Schema
	if err := input.Request.Validate(); err != nil {
		return contract.FeatureRequest{}, &api.APIError{Status: http.StatusBadRequest, Message: err.Error()}
	}
	return prepareMCPRemoteWorkspace(ctx, client, input.Target, input.Root, "files."+input.Request.Action, input.Request)
}
