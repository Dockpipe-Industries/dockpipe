package workflowapi

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const workspaceDeliveryRevisionKind = "dockpipe-workspace-delivery"

func (service *Service) PrepareWorkspaceDelivery(delivery api.WorkspaceWorkflowDelivery) api.Validation {
	revision := api.Revision{
		Kind: workspaceDeliveryRevisionKind, Worker: service.worker, Artifacts: delivery.Bundle.Artifacts, WorkspaceDelivery: &delivery,
	}
	revision.ID = workflowFingerprint(revision)
	revision.Digest = revision.ID
	if !validWorkspaceDeliveryRevision(revision) {
		return api.Validation{Diagnostics: []string{"invalid reviewed workflow delivery"}}
	}
	return service.retainRevision(copyRevision(revision))
}

func validWorkspaceDeliveryRevision(revision api.Revision) bool {
	delivery := revision.WorkspaceDelivery
	if revision.Kind != workspaceDeliveryRevisionKind || revision.Command != nil || revision.YAML != "" ||
		revision.Worker == (api.WorkflowWorker{}) || len(delivery.Bundle.Files) > infrastructure.MaxWorkspaceDeliveryFiles ||
		!validWorkflowArtifacts(revision.Artifacts) || !slices.Equal(revision.Artifacts, delivery.Bundle.Artifacts) {
		return false
	}
	decoded, err := hex.DecodeString(delivery.SourceDigest)
	if err != nil || len(decoded) != sha256.Size {
		return false
	}
	totalBytes := 0
	for _, file := range delivery.Bundle.Files {
		totalBytes += len(file.Data)
	}
	if totalBytes > infrastructure.MaxWorkspaceDeliveryBytes {
		return false
	}
	digest, err := delivery.Bundle.Digest()
	return err == nil && digest == delivery.BundleDigest && workflowFingerprint(revision) == revision.ID
}
