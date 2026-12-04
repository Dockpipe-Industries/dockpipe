package workflowapi

import (
	"context"
	"net/http"

	mcpmodel "dockpipe/src/lib/model/mcp"
)

func (client *Client) SearchMCPRegistry(ctx context.Context, input mcpmodel.RegistrySearch) (mcpmodel.RegistryPage, error) {
	var result mcpmodel.RegistryPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.mcp.registry.search", input, &result)
	return result, err
}

func (client *Client) MCPRegistryVersions(ctx context.Context, input mcpmodel.RegistryServer) (mcpmodel.RegistryPage, error) {
	var result mcpmodel.RegistryPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.mcp.registry.versions", input, &result)
	return result, err
}

func (client *Client) MCPRegistryVersion(ctx context.Context, input mcpmodel.RegistryVersion) (mcpmodel.RegistryRecord, error) {
	var result mcpmodel.RegistryRecord
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.mcp.registry.show", input, &result)
	return result, err
}

func (client *Client) ValidateMCPConfig(ctx context.Context) (mcpmodel.ProjectValidation, error) {
	var result mcpmodel.ProjectValidation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.mcp.config.validate", struct{}{}, &result)
	return result, err
}

func (client *Client) InspectMCPBundle(ctx context.Context, input mcpmodel.BundleInspectRequest) (mcpmodel.BundleInspection, error) {
	var result mcpmodel.BundleInspection
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.mcp.bundle.inspect", input, &result)
	return result, err
}
