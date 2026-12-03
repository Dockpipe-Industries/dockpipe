package workflowapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const pairedProfileRevisionKind = "dockpipe-paired-profile"

func (service *Service) PreparePairedProfile(input api.PairedProfileReview) api.Validation {
	if len(input.Arguments) != 0 {
		if err := contract.ValidateReviewedCLIArguments(input.Arguments); err != nil {
			return api.Validation{Diagnostics: []string{err.Error()}}
		}
		input.Arguments = slices.Clone(input.Arguments)
		if input.Profile == "" {
			bundle := contract.Bundle{CLIArguments: input.Arguments}
			input.BundleDigest, _ = bundle.Digest()
		} else {
			input.ProfileArgvSHA256 = contract.InstalledCLIArgumentsDigest(input.Arguments)
		}
	}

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
	if profile.Profile == "" {
		bundle := contract.Bundle{CLIArguments: profile.Arguments}
		digest, err := bundle.Digest()
		if err != nil || digest != profile.BundleDigest || profile.ProfileArgvSHA256 != "" {
			return false
		}
	} else {
		if !contract.ValidID(profile.Profile) || profile.BundleDigest != "" {
			return false
		}
		if len(profile.Arguments) != 0 {
			if contract.ValidateReviewedCLIArguments(profile.Arguments) != nil ||
				profile.ProfileArgvSHA256 != contract.InstalledCLIArgumentsDigest(profile.Arguments) {
				return false
			}
		} else if profile.ProfileArgvSHA256 != "" {
			return false
		}
	}

	fingerprint, err := hex.DecodeString(profile.BrokerFingerprint)
	worker := api.WorkflowWorker{Node: profile.Target.Node, Fingerprint: profile.Target.Fingerprint, Generation: profile.Target.Generation}
	return err == nil && len(fingerprint) == sha256.Size && hex.EncodeToString(fingerprint) == profile.BrokerFingerprint &&
		profile.Target.Validate() == nil && revision.Worker == worker &&
		revision.ID == pairedProfileFingerprint(*profile)
}

func pairedProfileFingerprint(profile api.PairedProfileReview) string {
	data, _ := json.Marshal(profile)
	sum := sha256.Sum256(append([]byte("dockpipe-paired-profile/v1\x00"), data...))
	return hex.EncodeToString(sum[:])
}
