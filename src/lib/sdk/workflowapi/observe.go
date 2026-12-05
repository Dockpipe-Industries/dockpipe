package workflowapi

import (
	"context"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/telemetry"
)

type RemoteContainerTarget struct {
	Target     contract.FeatureTarget `json:"target"`
	Read       bool                   `json:"read"`
	Control    bool                   `json:"control"`
	ReadIDs    []string               `json:"read_ids,omitempty"`
	ControlIDs []string               `json:"control_ids,omitempty"`
}

type RemoteContainerRequest struct {
	Target    contract.FeatureTarget `json:"target"`
	Action    string                 `json:"action"`
	Kind      string                 `json:"kind,omitempty"`
	Object    string                 `json:"object,omitempty"`
	Container string                 `json:"container,omitempty"`
}

func (client *Client) SystemSnapshot(ctx context.Context) (telemetry.Snapshot, error) {
	var result telemetry.Snapshot
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.system.snapshot", struct{}{}, &result)
	return result, err
}

func (client *Client) RemoteSystemCatalog(ctx context.Context) ([]contract.NodeStatus, error) {
	var nodes []contract.NodeStatus
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.system.remote.catalog", struct{}{}, &nodes)
	return nodes, err
}

func (client *Client) RemoteSystemSnapshot(ctx context.Context, input contract.MonitoringRequest) (telemetry.MachineSnapshot, error) {
	var result telemetry.MachineSnapshot
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.system.remote.snapshot", input, &result)
	return result, err
}

func (client *Client) ContainerInventory(ctx context.Context) (telemetry.DockerSnapshot, error) {
	var result telemetry.DockerSnapshot
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.containers.list", struct{}{}, &result)
	return result, err
}

func (client *Client) ContainerRead(ctx context.Context, input telemetry.ContainerReadRequest) (telemetry.ContainerReadResult, error) {
	var result telemetry.ContainerReadResult
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.containers.read", input, &result)
	return result, err
}

func (client *Client) ContainerControl(ctx context.Context, input telemetry.ContainerControlRequest) (telemetry.ContainerControlResult, error) {
	var result telemetry.ContainerControlResult
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.containers.control", input, &result)
	return result, err
}

func (client *Client) RemoteContainerCatalog(ctx context.Context) ([]RemoteContainerTarget, error) {
	var result []RemoteContainerTarget
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.containers.remote.catalog", struct{}{}, &result)
	return result, err
}

func (client *Client) PrepareRemoteContainer(ctx context.Context, input RemoteContainerRequest) (contract.FeatureRequest, error) {
	var result contract.FeatureRequest
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.containers.remote.prepare", input, &result)
	return result, err
}
