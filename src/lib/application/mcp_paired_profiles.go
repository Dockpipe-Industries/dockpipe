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

func registerMCPPairedProfileReview(registry workflowapi.Capabilities, state string, service *workflowapi.Service) error {
	return registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.prepare",
		"Prepare an exact installed workflow or CLI profile and paired worker for operator approval. Supply arguments to require the worker to match the exact installed argv.",
		func(client *remote.Client, ctx context.Context, request api.PairedProfileRequest) (api.Validation, error) {
			if request.Target.Validate() != nil || !contract.ValidID(request.Profile) {
				return api.Validation{}, deniedMCPAction()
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

			return api.Validation{}, deniedMCPAction()
		})
}

func openMCPPairedProfileBroker(state, fingerprint string) (*remote.Client, error) {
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

func runMCPPairedProfile(ctx context.Context, state string, review api.PairedProfileReview, id string) api.Run {
	client, err := openMCPPairedProfileBroker(state, review.BrokerFingerprint)
	if err != nil {
		return api.Run{Status: "failed", FailureReason: "the reviewed paired broker is unavailable"}
	}
	defer client.HTTP.CloseIdleConnections()

	submission := contract.Submission{
		ID: id, Node: review.Target.Node, Target: review.Target, Profile: review.Profile, ProfileArgvSHA256: review.ProfileArgvSHA256,
	}
	return runMonitoredMCPBundle(ctx, client, contract.SubmitRequest{Submission: submission})
}
