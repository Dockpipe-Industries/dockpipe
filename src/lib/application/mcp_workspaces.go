package application

import (
	"context"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPWorkspaces(registry workflowapi.Capabilities, workspace, state string) error {
	err := workflowapi.Register(registry, "dockpipe.workspace.current", "Read the canonical local workspace root selected by the service operator.",
		func(_ context.Context, _ mcpNoArguments) (api.LocalWorkspace, error) {
			return api.LocalWorkspace{Root: workspace}, nil
		})
	if err != nil || state == "" {
		return err
	}

	return registerMCPRemoteCatalog(registry, state, "dockpipe.workspace.paired",
		"List available paired workspace roots and their grants by exact worker identity.", pairedMCPWorkspaces)
}

func pairedMCPWorkspaces(client *remote.Client, ctx context.Context) ([]api.PairedWorkspaceTarget, error) {
	catalogs, err := client.FeatureCatalog(ctx)
	if err != nil {
		return nil, err
	}
	workspaces := make([]api.PairedWorkspaceTarget, 0, len(catalogs))
	for _, catalog := range catalogs {
		if len(catalog.Roots) > 0 {
			workspaces = append(workspaces, api.PairedWorkspaceTarget{Target: catalog.Target, Roots: catalog.Roots})
		}
	}
	return workspaces, nil
}
