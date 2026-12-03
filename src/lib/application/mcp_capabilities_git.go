package application

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/workspacegit"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPGit(registry workflowapi.Capabilities, workspace, grant string) error {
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
				return nil, deniedMCPAction()
			}
			snapshot, err := workspacegit.RunWorkspaceGitAtRoot(ctx, workspace, mcpGitEnvironment(), request)
			if errors.Is(err, workspacegit.ErrGrantedRepositoryRoot) {
				return nil, &api.APIError{Status: http.StatusBadRequest, Message: "Git capability requires the configured workspace to be the repository root"}
			}
			return snapshot, err
		})
}

func mcpGitEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		switch name {
		case "DOCKPIPE_MCP_TOKEN", "DOCKPIPE_MCP_OPERATOR_TOKEN", "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE",
			"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE":
			return true
		}
		return false
	})
}

func prepareMCPRemoteGit(client *remote.Client, ctx context.Context, input api.RemoteGitRequest) (contract.FeatureRequest, error) {
	action := "git." + input.Request.Action
	access := contract.FeatureAccess(action)
	if access == "" || input.Request.Workdir != "" || !contract.ValidID(input.Root) || input.Target.Validate() != nil {
		return contract.FeatureRequest{}, deniedMCPAction()
	}
	peers, err := client.FeatureCatalog(ctx)
	if err != nil {
		return contract.FeatureRequest{}, err
	}
	for _, peer := range peers {
		if peer.Target != input.Target {
			continue
		}
		for _, root := range peer.Roots {
			if root.ID != input.Root {
				continue
			}
			if access == "read" && root.GitRead || access == "write" && root.GitWrite || access == "publish" && root.GitPublish {
				return remote.NewFeatureRequest(input.Target, input.Root, action, input.Request, time.Now().Add(time.Minute))
			}
		}
	}
	return contract.FeatureRequest{}, deniedMCPAction()
}
