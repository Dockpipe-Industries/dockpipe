package workflowapi

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const (
	workspaceDeliveryRevisionKind     = "dockpipe-workspace-delivery"
	embeddedWorkspaceTestRevisionKind = "dockpipe-embedded-workspace-test"
	embeddedPackageRevisionKind       = "dockpipe-embedded-package"
)

func IsEmbeddedDelivery(revision api.Revision) bool {
	return revision.WorkspaceDelivery != nil && isEmbeddedDeliveryKind(revision.Kind)
}

func isEmbeddedDeliveryKind(kind string) bool {
	return kind == embeddedWorkspaceTestRevisionKind || kind == embeddedPackageRevisionKind
}

func (service *Service) PrepareWorkspaceDelivery(delivery api.WorkspaceWorkflowDelivery) api.Validation {
	return service.prepareWorkspaceDelivery(delivery, service.worker, workspaceDeliveryRevisionKind)
}

func (service *Service) PrepareEmbeddedWorkspaceTest(delivery api.WorkspaceWorkflowDelivery) api.Validation {
	return service.prepareWorkspaceDelivery(delivery, service.commandWorker, embeddedWorkspaceTestRevisionKind)
}

func (service *Service) PrepareEmbeddedPackage(delivery api.WorkspaceWorkflowDelivery) api.Validation {
	return service.prepareWorkspaceDelivery(delivery, service.commandWorker, embeddedPackageRevisionKind)
}

func (service *Service) prepareWorkspaceDelivery(delivery api.WorkspaceWorkflowDelivery, worker api.WorkflowWorker, kind string) api.Validation {
	revision := api.Revision{
		Kind: kind, Worker: worker, Artifacts: delivery.Bundle.Artifacts, WorkspaceDelivery: &delivery,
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
	switch revision.Kind {
	case workspaceDeliveryRevisionKind:
	case embeddedWorkspaceTestRevisionKind:
		if delivery.Bundle.TestScript == "" {
			return false
		}
	case embeddedPackageRevisionKind:
		if delivery.Bundle.TestScript != "" || !delivery.Bundle.HasPackageWorkflowManifest() {
			return false
		}
	default:
		return false
	}
	if revision.Command != nil || revision.YAML != "" ||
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
