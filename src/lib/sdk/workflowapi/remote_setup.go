package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

func (client *Client) RemoteSetupStatus(ctx context.Context) (contract.SetupReadiness, error) {
	var status contract.SetupReadiness
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.setup.status", struct{}{}, &status)
	return status, err
}

func (client *Client) RemoteNodes(ctx context.Context) ([]contract.NodeStatus, error) {
	var nodes []contract.NodeStatus
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.nodes", struct{}{}, &nodes)
	return nodes, err
}

func (client *Client) RemoteConnectionGroups(ctx context.Context) ([]contract.ConnectionGroupView, error) {
	var groups []contract.ConnectionGroupView
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.groups.list", struct{}{}, &groups)
	return groups, err
}

func (client *Client) PreviewRemoteConnectionGroup(ctx context.Context, input contract.GroupPreview) (contract.FeatureTarget, error) {
	var target contract.FeatureTarget
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.remote.groups.preview", input, &target)
	return target, err
}
