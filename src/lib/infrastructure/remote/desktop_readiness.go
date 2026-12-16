package remote

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const desktopReadinessPath = "/v1/desktop-readiness"

type desktopReadinessRequest struct {
	Schema string `json:"schema"`
}

type desktopReadinessProof struct {
	Schema          string                   `json:"schema"`
	Node            string                   `json:"node"`
	Fingerprint     string                   `json:"fingerprint"`
	Catalog         *contract.DesktopCatalog `json:"catalog,omitempty"`
	RemainingMillis int64                    `json:"remaining_millis"`
}

// Read only the authenticated worker's own publication. Do not create an epoch,
// renew the catalog, reserve a session, or disclose display or session details.
func (broker *Broker) desktopReadiness(node string, raw []byte) (desktopReadinessProof, error) {
	var request desktopReadinessRequest
	fingerprint := remoteidentity.Fingerprint(broker.state.Nodes[node].MachineKey)
	if fingerprint == "" || Decode(raw, &request) != nil || request.Schema != contract.DesktopVersion {
		return desktopReadinessProof{}, errors.New("desktop readiness requires a paired worker identity")
	}

	proof := desktopReadinessProof{Schema: contract.DesktopVersion, Node: node, Fingerprint: fingerprint}
	if broker.desktops == nil {
		return proof, nil
	}

	catalog, exists := broker.desktops.catalogs[node]
	if !exists || !broker.desktopCatalogCurrent(catalog) {
		return proof, nil
	}

	age := time.Since(catalog.ReceivedAt)
	if age < 0 || age >= contract.DesktopCatalogFreshness {
		return proof, nil
	}

	catalog.Epoch = broker.desktops.epoch
	catalog.Displays = nil
	proof.Catalog = &catalog
	proof.RemainingMillis = (contract.DesktopCatalogFreshness - age).Milliseconds()
	return proof, nil
}

// DesktopReadiness separates saved owner consent, authenticated enrollment,
// and the capabilities currently offered by the matching native bridge.
type DesktopReadiness struct {
	Node              string `json:"node"`
	Endpoint          string `json:"endpoint"`
	WorkerFingerprint string `json:"worker_fingerprint"`
	BrokerFingerprint string `json:"broker_fingerprint"`
	ProviderArtifact  string `json:"provider_artifact"`
	ViewGranted       bool   `json:"view_granted"`
	InputGranted      bool   `json:"input_granted"`
	Verified          bool   `json:"verified"`
	ViewReady         bool   `json:"view_ready"`
	InputReady        bool   `json:"input_ready"`
	Detail            string `json:"detail"`
	Instance          string `json:"instance"`
	Epoch             string `json:"epoch"`
}

func InspectDesktopReadiness(ctx context.Context, root string) (DesktopReadiness, error) {
	var status DesktopReadiness
	if err := ctx.Err(); err != nil {
		return status, err
	}

	permissions, permissionErr := LoadDesktopPermissions(root)
	if permissionErr == nil {
		status.ViewGranted = permissions.View
		status.InputGranted = permissions.Input
		status.ProviderArtifact = permissions.Provider.Artifact
	}

	var config contract.WorkerConfig
	if err := ReadPrivate(filepath.Join(root, "worker.json"), &config); err != nil ||
		config.Schema != contract.Version || !contract.ValidID(config.Node) || contract.Endpoint(config.Endpoint) != nil {
		status.Detail = "Select a state directory with a valid worker pairing."
		return status, nil
	}

	status.Node = config.Node
	status.Endpoint = config.Endpoint
	status.WorkerFingerprint = remoteidentity.Fingerprint(config.MachineKey)
	status.BrokerFingerprint = remoteidentity.Fingerprint(config.BrokerKey)

	client, err := NewWorkerClient(config)
	if err != nil || client.Identity == nil || !validMachineNonce(config.Token) {
		status.Detail = "Desktop verification requires valid paired worker and broker keys."
		return status, nil
	}
	defer client.HTTP.CloseIdleConnections()

	// A single proof must fit inside the provider's publication window.
	probe, cancel := context.WithTimeout(ctx, contract.DesktopCatalogFreshness)
	defer cancel()
	started := time.Now()
	var proof desktopReadinessProof
	err = client.Call(probe, desktopReadinessPath, desktopReadinessRequest{Schema: contract.DesktopVersion}, &proof)
	if ctx.Err() != nil {
		return status, ctx.Err()
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrMachineAdmissionRejected):
			status.Detail = "Broker rejected this worker pairing. Check the selected state directory."
		case IsAuthenticatedRejection(err):
			status.Detail = "Broker rejected desktop readiness. Check broker version and worker enrollment."
		default:
			status.Detail = "Could not verify the paired worker and broker. Check connectivity and the selected state directory."
		}
		return status, nil
	}

	if proof.Schema != contract.DesktopVersion || proof.Node != status.Node || proof.Fingerprint != status.WorkerFingerprint {
		status.Detail = "Broker enrollment differs from this worker profile."
		return status, nil
	}
	status.Verified = true

	if permissionErr != nil {
		status.Detail = "Desktop grants are missing or invalid for this worker."
		return status, nil
	}
	status.applyDesktopProof(permissions, proof, time.Since(started))
	return status, nil
}

func (status *DesktopReadiness) applyDesktopProof(permissions DesktopPermissions, proof desktopReadinessProof, elapsed time.Duration) {
	// Subtract the full round trip so an old publication cannot appear live
	// after a delayed response. Broker and worker clocks need not agree.
	catalog := proof.Catalog
	if catalog == nil || proof.RemainingMillis <= elapsed.Milliseconds() || proof.RemainingMillis > contract.DesktopCatalogFreshness.Milliseconds() {
		status.Detail = "The broker has no current desktop provider for this worker."
		return
	}

	if catalog.Validate() != nil || !contract.ValidDesktopEpoch(catalog.Epoch) ||
		catalog.Target.Node != status.Node || catalog.Target.Fingerprint != status.WorkerFingerprint {
		status.Verified = false
		status.Detail = "The desktop publication does not match this worker identity."
		return
	}

	status.Instance = catalog.Target.Generation
	status.Epoch = catalog.Epoch
	if catalog.Provider != permissions.Provider {
		status.Detail = "The active desktop provider differs from the saved provider."
		return
	}

	status.ViewReady = status.ViewGranted && catalog.View
	status.InputReady = status.InputGranted && catalog.Input
	switch {
	case !status.ViewGranted:
		status.Detail = "Desktop viewing is disabled in the saved grants."
	case !status.ViewReady:
		status.Detail = "The provider is active but viewing is unavailable. Check screen capture consent."
	case status.InputGranted && !status.InputReady:
		status.Detail = "Viewing is ready but input is unavailable. Check input consent."
	default:
		status.Detail = "The broker confirms desktop readiness for the saved grants."
	}
}
