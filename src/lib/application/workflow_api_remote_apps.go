package application

import (
	"context"
	"net/http"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const remoteAppPageSize = 8

func registerRemoteApps(registry workflowapi.Capabilities, state string) error {
	if err := registerRemoteCall(registry, state, "dockpipe.remote.app.list",
		"List granted installed apps and presentation details on one exact worker.", listRemoteApps); err != nil {
		return err
	}
	if err := registerRemoteCall(registry, state, "dockpipe.remote.app.start",
		"Start a granted installed app on its captured worker. Use the job ID with the existing remote workflow monitor.", startRemoteApp); err != nil {
		return err
	}
	if err := registerRemoteCall(registry, state, "dockpipe.remote.app.browser",
		"Resolve a granted web app to its address and authorized browser renderer on the same paired machine.", resolveRemoteAppBrowser); err != nil {
		return err
	}
	return registerRemoteCall(registry, state, "dockpipe.remote.app.desktop",
		"Resolve a granted desktop app to an authorized native viewer on the same paired machine.", resolveRemoteAppDesktop)
}

func listRemoteApps(client *remote.Client, ctx context.Context, input api.RemoteAppListRequest) (api.RemoteAppPage, error) {
	if input.Target.Validate() != nil || input.Offset < 0 || input.Offset > contract.MaxProfiles ||
		input.Limit < 0 || input.Limit > remoteAppPageSize {
		return api.RemoteAppPage{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an exact worker and a bounded app page"}
	}
	apps, err := remoteAppsForTarget(client, ctx, input.Target)
	if err != nil {
		return api.RemoteAppPage{}, err
	}

	limit := input.Limit
	if limit == 0 {
		limit = remoteAppPageSize
	}
	offset := min(input.Offset, len(apps))
	end := min(offset+limit, len(apps))
	page := api.RemoteAppPage{Target: input.Target, Apps: append([]contract.RemoteApp{}, apps[offset:end]...)}
	if end < len(apps) {
		page.NextOffset = end
	}
	return page, nil
}

func startRemoteApp(client *remote.Client, ctx context.Context, input api.RemoteAppStartRequest) (contract.Job, error) {
	submission := contract.Submission{ID: input.JobID, Target: input.Target, Node: input.Target.Node, Profile: input.Profile, ProfileArgvSHA256: input.ProfileArgvSHA256}
	if input.Target.Validate() != nil || submission.Validate() != nil {
		return contract.Job{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an exact worker, an installed app profile, and a job ID"}
	}

	if _, err := remoteAppForTarget(client, ctx, input.Target, input.Profile); err != nil {
		return contract.Job{}, err
	}

	return submitMonitoredJob(ctx, client, contract.SubmitRequest{Submission: submission})
}

func resolveRemoteAppBrowser(client *remote.Client, ctx context.Context, input api.RemoteAppBrowserRequest) (api.RemoteAppBrowser, error) {
	if input.Target.Validate() != nil || !contract.ValidID(input.Profile) {
		return api.RemoteAppBrowser{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an exact worker and installed web app profile"}
	}
	app, err := remoteAppForTarget(client, ctx, input.Target, input.Profile)
	if err != nil {
		return api.RemoteAppBrowser{}, err
	}
	if app.Kind != contract.AppKindWeb {
		return api.RemoteAppBrowser{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "the selected app does not advertise a web presentation"}
	}

	catalogs, err := client.BrowserNetworkCatalog(ctx)
	if err != nil {
		return api.RemoteAppBrowser{}, err
	}
	for _, catalog := range catalogs {
		target := catalog.Target
		if catalog.Enabled && catalog.BrowserRenderer != "" &&
			target.Node == input.Target.Node && target.Fingerprint == input.Target.Fingerprint {
			return api.RemoteAppBrowser{Target: target, Address: app.URL}, nil
		}
	}
	return api.RemoteAppBrowser{}, &api.APIError{Status: http.StatusNotFound, Message: "no authorized browser renderer is available on the app machine"}
}

func resolveRemoteAppDesktop(client *remote.Client, ctx context.Context, input api.RemoteAppDesktopRequest) (api.DesktopViewerOpen, error) {
	mode := input.Mode
	if mode == "" {
		mode = "view"
	}
	if input.Target.Validate() != nil || !contract.ValidID(input.Profile) || mode != "view" && mode != "control" {
		return api.DesktopViewerOpen{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an exact worker, installed desktop app profile, and view or control mode"}
	}
	app, err := remoteAppForTarget(client, ctx, input.Target, input.Profile)
	if err != nil {
		return api.DesktopViewerOpen{}, err
	}
	if app.Kind != contract.AppKindDesktop {
		return api.DesktopViewerOpen{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "the selected app does not advertise a desktop presentation"}
	}

	catalogs, err := client.DesktopCatalog(ctx)
	if err != nil {
		return api.DesktopViewerOpen{}, err
	}
	for _, catalog := range catalogs {
		target := catalog.Target
		if catalog.View && (mode == "view" || catalog.Input) &&
			target.Node == input.Target.Node && target.Fingerprint == input.Target.Fingerprint {
			return api.DesktopViewerOpen{Target: target, Provider: catalog.Provider, Epoch: catalog.Epoch, Mode: mode}, nil
		}
	}
	return api.DesktopViewerOpen{}, &api.APIError{Status: http.StatusNotFound, Message: "no authorized desktop provider supports the requested mode on the app machine"}
}

func remoteAppForTarget(client *remote.Client, ctx context.Context, target contract.FeatureTarget, profile string) (contract.RemoteApp, error) {
	apps, err := remoteAppsForTarget(client, ctx, target)
	if err != nil {
		return contract.RemoteApp{}, err
	}
	for _, app := range apps {
		if app.Profile == profile {
			return app, nil
		}
	}
	return contract.RemoteApp{}, capabilityDenied()
}

func remoteAppsForTarget(client *remote.Client, ctx context.Context, target contract.FeatureTarget) ([]contract.RemoteApp, error) {
	catalogs, err := client.FeatureCatalog(ctx)
	if err != nil {
		return nil, err
	}
	for _, catalog := range catalogs {
		if catalog.Target == target {
			return catalog.Apps, nil
		}
	}
	return nil, capabilityDenied()
}
