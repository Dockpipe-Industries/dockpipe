package application

import (
	"context"
	"errors"
	"net/http"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPRemoteSetup(registry workflowapi.Capabilities, state string) error {
	if err := workflowapi.Register(registry, "dockpipe.remote.setup.status",
		"Check the configured broker session and return any required operator setup or sign-in action.",
		func(ctx context.Context, _ mcpNoArguments) (contract.SetupReadiness, error) {
			readiness := remotecmd.ScopedSetupReadiness(ctx, state)
			return readiness, ctx.Err()
		}); err != nil {
		return err
	}
	if err := registerMCPRemoteCatalog(registry, state, "dockpipe.remote.nodes",
		"List enrolled workers visible to the signed-in scoped operator.", mcpRemoteNodes); err != nil {
		return err
	}
	if err := registerMCPRemoteCatalog(registry, state, "dockpipe.remote.groups.list",
		"List workflow connection groups and members granted to the scoped operator.",
		func(client *remote.Client, ctx context.Context) ([]contract.ConnectionGroupView, error) {
			var groups []contract.ConnectionGroupView
			err := client.Call(ctx, "/v1/group-list", struct{}{}, &groups)
			return groups, err
		}); err != nil {
		return err
	}

	return registerMCPRemoteCall(registry, state, "dockpipe.remote.groups.preview",
		"Resolve an authorized workflow connection group to the exact worker, without dispatching an operation.", previewMCPRemoteGroup)
}

func mcpRemoteNodes(client *remote.Client, ctx context.Context) ([]contract.NodeStatus, error) {
	var nodes []contract.NodeStatus
	err := client.Call(ctx, "/v1/nodes", struct{}{}, &nodes)
	return nodes, err
}

func previewMCPRemoteGroup(client *remote.Client, ctx context.Context, input contract.GroupPreview) (contract.FeatureTarget, error) {
	var selected contract.FeatureTarget
	if input.Group == "" || input.ValidateSelection() != nil ||
		input.Root != "" && !contract.ValidID(input.Root) ||
		input.Target != (contract.FeatureTarget{}) && input.Target.Validate() != nil {
		return selected, &api.APIError{Status: http.StatusBadRequest, Message: "a valid connection group and optional exact target and root are required"}
	}
	if err := client.Call(ctx, "/v1/group-preview", input, &selected); err != nil {
		return selected, err
	}
	if selected.Validate() != nil || input.Target != (contract.FeatureTarget{}) && selected != input.Target {
		return contract.FeatureTarget{}, errors.New("broker returned an invalid connection group target")
	}
	return selected, nil
}
