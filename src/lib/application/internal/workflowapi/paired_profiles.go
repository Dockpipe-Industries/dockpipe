package workflowapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const pairedProfileRevisionKind = "dockpipe-paired-profile"

func (service *Service) PreparePairedProfile(input api.PairedProfileReview) api.Validation {
	revision := api.Revision{
		Kind: pairedProfileRevisionKind, PairedProfile: &input,
		Worker: api.WorkflowWorker{Node: input.Target.Node, Fingerprint: input.Target.Fingerprint, Generation: input.Target.Generation},
	}
	revision.ID = pairedProfileFingerprint(input)
	revision.Digest = revision.ID
	if !validPairedProfileRevision(revision) {
		return api.Validation{Diagnostics: []string{"an exact authorized broker, worker and installed profile are required"}}
	}

	return service.retainRevision(revision)
}

func validPairedProfileRevision(revision api.Revision) bool {
	profile := revision.PairedProfile
	if profile == nil || revision.Kind != pairedProfileRevisionKind || revision.Command != nil || revision.WorkspaceDelivery != nil ||
		revision.ProvisioningWorkflow != nil || revision.YAML != "" || len(revision.Artifacts) != 0 {
		return false
	}
	fingerprint, err := hex.DecodeString(profile.BrokerFingerprint)
	worker := api.WorkflowWorker{Node: profile.Target.Node, Fingerprint: profile.Target.Fingerprint, Generation: profile.Target.Generation}
	return err == nil && len(fingerprint) == sha256.Size && hex.EncodeToString(fingerprint) == profile.BrokerFingerprint &&
		profile.Target.Validate() == nil && contract.ValidID(profile.Profile) && revision.Worker == worker &&
		revision.ID == pairedProfileFingerprint(*profile)
}

func pairedProfileFingerprint(profile api.PairedProfileReview) string {
	data, _ := json.Marshal(profile)
	sum := sha256.Sum256(append([]byte("dockpipe-paired-profile/v1\x00"), data...))
	return hex.EncodeToString(sum[:])
}
