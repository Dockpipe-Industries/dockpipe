package application

import (
	"context"
	"net/http"
	"slices"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const mcpRemoteAppPageSize = 8

func registerMCPRemoteApps(registry workflowapi.Capabilities, state string) error {
	if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.app.list",
		"List granted installed apps and presentation details on one exact worker.", listMCPRemoteApps); err != nil {
		return err
	}
	return registerMCPRemoteCall(registry, state, "dockpipe.remote.app.start",
		"Start a granted installed app on its captured worker. Use the job ID with the existing remote workflow monitor.", startMCPRemoteApp)
}

func listMCPRemoteApps(client *remote.Client, ctx context.Context, input api.RemoteAppListRequest) (api.RemoteAppPage, error) {
	if input.Target.Validate() != nil || input.Offset < 0 || input.Offset > contract.MaxProfiles ||
		input.Limit < 0 || input.Limit > mcpRemoteAppPageSize {
		return api.RemoteAppPage{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an exact worker and a bounded app page"}
	}
	apps, err := mcpRemoteAppsForTarget(client, ctx, input.Target)
	if err != nil {
		return api.RemoteAppPage{}, err
	}

	limit := input.Limit
	if limit == 0 {
		limit = mcpRemoteAppPageSize
	}
	offset := min(input.Offset, len(apps))
	end := min(offset+limit, len(apps))
	page := api.RemoteAppPage{Target: input.Target, Apps: append([]contract.RemoteApp{}, apps[offset:end]...)}
	if end < len(apps) {
		page.NextOffset = end
	}
	return page, nil
}

func startMCPRemoteApp(client *remote.Client, ctx context.Context, input api.RemoteAppStartRequest) (contract.Job, error) {
	submission := contract.Submission{ID: input.JobID, Target: input.Target, Node: input.Target.Node, Profile: input.Profile}
	if input.Target.Validate() != nil || submission.Validate() != nil {
		return contract.Job{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an exact worker, an installed app profile, and a job ID"}
	}

	apps, err := mcpRemoteAppsForTarget(client, ctx, input.Target)
	if err != nil {
		return contract.Job{}, err
	}
	if !slices.ContainsFunc(apps, func(app contract.RemoteApp) bool { return app.Profile == input.Profile }) {
		return contract.Job{}, deniedMCPAction()
	}

	return submitMonitoredMCPJob(ctx, client, contract.SubmitRequest{Submission: submission})
}

func mcpRemoteAppsForTarget(client *remote.Client, ctx context.Context, target contract.FeatureTarget) ([]contract.RemoteApp, error) {
	catalogs, err := client.FeatureCatalog(ctx)
	if err != nil {
		return nil, err
	}
	for _, catalog := range catalogs {
		if catalog.Target == target {
			return catalog.Apps, nil
		}
	}
	return nil, deniedMCPAction()
}
