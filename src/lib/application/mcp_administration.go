package application

import (
	"context"
	"errors"
	"net/http"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure/mcpbundle"
	"dockpipe/src/lib/infrastructure/workspacefiles"
	mcpmodel "dockpipe/src/lib/model/mcp"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPAdministration(registry workflowapi.Capabilities, workspace string, client mcpRegistryReader) error {
	if err := workflowapi.Register(registry, "dockpipe.mcp.registry.search",
		"Search the official MCP registry with a bounded page size and optional cursor.",
		func(ctx context.Context, input mcpmodel.RegistrySearch) (mcpmodel.RegistryPage, error) {
			return client.Search(ctx, input)
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.mcp.registry.versions",
		"Read version metadata for a server in the official MCP registry.",
		func(ctx context.Context, input mcpmodel.RegistryServer) (mcpmodel.RegistryPage, error) {
			return client.Versions(ctx, input.Name)
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.mcp.registry.show",
		"Read an exact server version from the official MCP registry. An empty version selects latest.",
		func(ctx context.Context, input mcpmodel.RegistryVersion) (mcpmodel.RegistryRecord, error) {
			if input.Version == "" {
				input.Version = "latest"
			}
			return client.Version(ctx, input.Name, input.Version)
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.mcp.config.validate",
		"Validate the served workspace's MCP configuration and return a credential-free summary.",
		func(ctx context.Context, _ noCapabilityArguments) (mcpmodel.ProjectValidation, error) {
			return validateWorkspaceMCPConfig(ctx, workspace)
		}); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.mcp.bundle.inspect",
		"Inspect a workspace-relative MCPB archive using its exact SHA-256 and target platform.",
		func(ctx context.Context, input mcpmodel.BundleInspectRequest) (mcpmodel.BundleInspection, error) {
			return mcpbundle.InspectWorkspace(ctx, workspace, input)
		})
}

// The validator returns a summary and can inspect larger files than the editor.
const maxMCPValidationBytes = 8 << 20

func validateWorkspaceMCPConfig(ctx context.Context, workspace string) (mcpmodel.ProjectValidation, error) {
	path := domain.DockpipeProjectConfigFileName
	content, err := workspacefiles.ReadRootFile(ctx, workspace, path, maxMCPValidationBytes)
	if errors.Is(err, workspacefiles.ErrLimit) {
		return mcpmodel.ProjectValidation{}, &api.APIError{Status: http.StatusRequestEntityTooLarge, Message: "workspace MCP configuration exceeds the 8 MiB validation limit"}
	}
	if err != nil {
		return mcpmodel.ProjectValidation{}, err
	}
	config, err := domain.ParseDockpipeProjectConfig(path, content)
	if err != nil {
		return mcpmodel.ProjectValidation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "workspace MCP configuration is invalid"}
	}
	return projectMCPValidation(config)
}
