package application

import (
	"context"
	"errors"
	"slices"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerPairedProfileReview(registry workflowapi.Capabilities, state string, service *workflowapi.Service) error {
	err := registerRemoteCall(registry, state, "dockpipe.remote.workflow.prepare",
		"Prepare an exact installed workflow or CLI profile and paired worker for operator approval. Supply arguments to require the worker to match the exact installed argv.",
		func(client *remote.Client, ctx context.Context, request api.PairedProfileRequest) (api.Validation, error) {
			if request.Target.Validate() != nil || !contract.ValidID(request.Profile) {
				return api.Validation{}, capabilityDenied()
			}

			catalogs, err := client.InstalledWorkflowCatalog(ctx)
			if err != nil {
				return api.Validation{}, err
			}
			for _, entry := range catalogs {
				if entry.Target == request.Target && slices.Contains(entry.WorkflowProfiles, request.Profile) {
					review := api.PairedProfileReview{PairedProfileRequest: request, BrokerFingerprint: remoteidentity.Fingerprint(client.BrokerKey)}
					return service.PreparePairedProfile(review), nil
				}
			}

			return api.Validation{}, capabilityDenied()
		})
	if err != nil {
		return err
	}

	return registerRemoteCall(registry, state, "dockpipe.remote.cli.prepare",
		"Prepare exact DockPipe argv for reviewed delivery to a paired worker with a CLI workdir and a digest grant.",
		func(client *remote.Client, ctx context.Context, input api.PairedCLIRequest) (api.Validation, error) {
			if input.Target.Validate() != nil {
				return api.Validation{}, capabilityDenied()
			}
			if err := contract.ValidateReviewedCLIArguments(input.Arguments); err != nil {
				return api.Validation{Diagnostics: []string{err.Error()}}, nil
			}

			catalogs, err := client.InstalledWorkflowCatalog(ctx)
			if err != nil {
				return api.Validation{}, err
			}
			if !slices.ContainsFunc(catalogs, func(entry contract.FeatureCatalog) bool { return entry.Target == input.Target }) {
				return api.Validation{}, capabilityDenied()
			}

			review := api.PairedProfileReview{
				PairedProfileRequest: api.PairedProfileRequest{Target: input.Target, Arguments: input.Arguments},
				BrokerFingerprint:    remoteidentity.Fingerprint(client.BrokerKey),
			}
			return service.PreparePairedProfile(review), nil
		})

}

func openPairedProfileBroker(state, fingerprint string) (*remote.Client, error) {
	client, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		return nil, err
	}
	if remoteidentity.Fingerprint(client.BrokerKey) != fingerprint {
		client.HTTP.CloseIdleConnections()
		return nil, errors.New("the reviewed broker identity changed")
	}

	return client, nil
}

func runPairedProfile(ctx context.Context, state string, review api.PairedProfileReview, id string) api.Run {
	client, err := openPairedProfileBroker(state, review.BrokerFingerprint)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "the reviewed paired broker is unavailable"}
	}
	defer client.HTTP.CloseIdleConnections()

	return runMonitoredBundle(ctx, client, pairedProfileRequest(review, id))
}

func pairedProfileRequest(review api.PairedProfileReview, id string) contract.SubmitRequest {
	submission := contract.Submission{
		ID: id, Node: review.Target.Node, Target: review.Target, Profile: review.Profile, ProfileArgvSHA256: review.ProfileArgvSHA256,
	}
	request := contract.SubmitRequest{Submission: submission}
	if review.BundleDigest != "" {
		request.BundleHash = review.BundleDigest
		request.Bundle = &contract.Bundle{CLIArguments: review.Arguments}
	}

	return request
}
