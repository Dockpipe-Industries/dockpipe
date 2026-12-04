package application

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/workspacegit"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerGit(registry workflowapi.Capabilities, workspace, grant string) error {
	description := "Read Git status, diffs, history or reviewed state in the configured repository."
	switch grant {
	case "git.write":
		description = "Change the configured Git repository using its current review snapshot and confirmation requirements."
	case "git.publish":
		description = "Publish a reviewed branch or tag using the configured repository's existing Git remote."
	}
	return workflowapi.Register(registry, "dockpipe."+grant, description,
		func(ctx context.Context, request workspacegit.WorkspaceGitRequest) (*workspacegit.WorkspaceGitSnapshot, error) {
			if "git."+contract.FeatureAccess("git."+request.Action) != grant {
				return nil, capabilityDenied()
			}
			snapshot, err := workspacegit.RunWorkspaceGitAtRoot(ctx, workspace, workspaceGitEnvironment(), request)
			if errors.Is(err, workspacegit.ErrGrantedRepositoryRoot) {
				return nil, &api.APIError{Status: http.StatusBadRequest, Message: "Git capability requires the configured workspace to be the repository root"}
			}
			if errors.Is(err, workspacegit.ErrSnapshotChanged) {
				return nil, &api.APIError{Status: http.StatusUnprocessableEntity, Message: workspacegit.ErrSnapshotChanged.Error()}
			}
			return snapshot, err
		})
}

func workspaceGitEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		switch name {
		case "DOCKPIPE_API_TOKEN", "DOCKPIPE_API_OPERATOR_TOKEN", "DOCKPIPE_MCP_TOKEN", "DOCKPIPE_MCP_OPERATOR_TOKEN", "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE",
			"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE":
			return true
		}
		return false
	})
}

func prepareRemoteGit(client *remote.Client, ctx context.Context, input api.RemoteGitRequest) (contract.FeatureRequest, error) {
	if input.Request.Workdir != "" {
		return contract.FeatureRequest{}, capabilityDenied()
	}
	return prepareRemoteWorkspace(ctx, client, input.Target, input.Root, "git."+input.Request.Action, input.Request)
}
