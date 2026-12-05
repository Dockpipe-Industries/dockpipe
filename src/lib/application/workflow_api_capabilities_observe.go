package application

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/telemetry"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerObservability(registry workflowapi.Capabilities, workspace, name string) error {
	switch name {
	case "system":
		if err := registerSystemProcesses(registry); err != nil {
			return err
		}
		return workflowapi.Register(registry, "dockpipe.system.snapshot", "Inspect this host's processes and resource usage.",
			func(ctx context.Context, _ noCapabilityArguments) (telemetry.Snapshot, error) {
				return infrastructure.ReadExecutionSnapshot(ctx, workspace, true, true)
			})
	case "containers.read":
		if err := workflowapi.Register(registry, "dockpipe.containers.list", "Inspect local Docker inventory.",
			func(ctx context.Context, _ noCapabilityArguments) (telemetry.DockerSnapshot, error) {
				return infrastructure.CollectLocalContainerInventory(ctx)
			}); err != nil {
			return err
		}

		return workflowapi.Register(registry, "dockpipe.containers.read", "Inspect an exact Docker resource or retrieve its bounded logs.", infrastructure.ReadContainer)
	default:
		return workflowapi.Register(registry, "dockpipe.containers.control", "Apply a supported control to an exact local container.", infrastructure.ControlContainer)
	}
}

func registerRemoteObservability(registry workflowapi.Capabilities, state string) error {
	if err := registerRemoteSystemProcesses(registry, state); err != nil {
		return err
	}
	if err := registerRemoteCatalog(registry, state, "dockpipe.system.remote.catalog", "List paired identities with granted system or container monitoring.", remoteSystemCatalog); err != nil {
		return err
	}
	if err := registerRemoteCall(registry, state, "dockpipe.system.remote.snapshot", "Read the latest authorized sample from an exact paired host.", remoteSystemSnapshot); err != nil {
		return err
	}
	if err := registerRemoteCatalog(registry, state, "dockpipe.containers.remote.catalog", "List paired Docker targets and their permitted inventory and control scopes.", remoteContainerCatalog); err != nil {
		return err
	}
	return registerRemoteCall(registry, state, "dockpipe.containers.remote.prepare", "Prepare inventory, detail, logs or lifecycle control for an exact granted Docker resource.", prepareRemoteContainer)
}

func remoteSystemCatalog(client *remote.Client, ctx context.Context) ([]contract.NodeStatus, error) {
	nodes, err := remoteNodes(client, ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(nodes, func(node contract.NodeStatus) bool {
		return node.Access == nil || !node.Access.MonitoringSystem && !node.Access.MonitoringContainers
	}), nil
}

func remoteSystemSnapshot(client *remote.Client, ctx context.Context, input contract.MonitoringRequest) (telemetry.MachineSnapshot, error) {
	fingerprint, err := hex.DecodeString(input.Fingerprint)
	if err != nil || len(fingerprint) != 32 || strings.ToLower(input.Fingerprint) != input.Fingerprint || !contract.ValidID(input.Node) {
		return telemetry.MachineSnapshot{}, capabilityDenied()
	}
	var result telemetry.MachineSnapshot
	if err := client.Call(ctx, "/v1/observe", input, &result); err != nil {
		return telemetry.MachineSnapshot{}, err
	}
	if result.Node != input.Node || result.Schema != telemetry.MachineSchema {
		return telemetry.MachineSnapshot{}, errors.New("paired monitoring response changed its identity")
	}
	return result, nil
}

func remoteContainerCatalog(client *remote.Client, ctx context.Context) ([]api.RemoteContainerTarget, error) {
	peers, err := client.FeatureCatalog(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]api.RemoteContainerTarget, 0, len(peers))
	for _, peer := range peers {
		if peer.DockerRead || peer.DockerControl {
			result = append(result, api.RemoteContainerTarget{Target: peer.Target, Read: peer.DockerRead, Control: peer.DockerControl,
				ReadIDs: peer.ScopedContainerReads, ControlIDs: peer.ScopedContainerControls})
		}
	}
	return result, nil
}

func prepareRemoteContainer(client *remote.Client, ctx context.Context, input api.RemoteContainerRequest) (contract.FeatureRequest, error) {
	if input.Target.Validate() != nil {
		return contract.FeatureRequest{}, capabilityDenied()
	}
	peers, err := remoteContainerCatalog(client, ctx)
	if err != nil {
		return contract.FeatureRequest{}, err
	}
	peer := slices.IndexFunc(peers, func(peer api.RemoteContainerTarget) bool { return peer.Target == input.Target })
	if peer < 0 || !containerOperationGranted(peers[peer], input) {
		return contract.FeatureRequest{}, capabilityDenied()
	}
	payload := struct {
		Kind      string `json:"kind,omitempty"`
		Object    string `json:"object,omitempty"`
		Container string `json:"container,omitempty"`
	}{Kind: input.Kind, Object: input.Object, Container: input.Container}
	return newFeatureRequest(input.Target, "", "containers."+input.Action, payload)
}

func containerOperationGranted(peer api.RemoteContainerTarget, input api.RemoteContainerRequest) bool {
	switch input.Action {
	case "snapshot":
		return peer.Read
	case "inspect", "logs":
		return peer.Read && (len(peer.ReadIDs) == 0 || input.Kind == "container" && slices.Contains(peer.ReadIDs, input.Object))
	case "start", "stop", "restart":
		return peer.Control && (len(peer.ControlIDs) == 0 || slices.Contains(peer.ControlIDs, input.Container))
	}
	return false
}
