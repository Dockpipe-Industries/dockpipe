package application

import (
	"context"
	"net/http"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPDesktopSetup(registry workflowapi.Capabilities, state string) error {
	return workflowapi.Register(registry, "dockpipe.desktop.setup.status",
		"Check scoped sign-in, provider availability and the operator action needed for desktop view or control.",
		func(ctx context.Context, input api.DesktopSetupRequest) (api.DesktopSetupReadiness, error) {
			return readMCPDesktopSetup(ctx, state, input)
		})
}

func readMCPDesktopSetup(ctx context.Context, state string, input api.DesktopSetupRequest) (api.DesktopSetupReadiness, error) {
	if input.Mode != "" && input.Mode != "view" && input.Mode != "control" {
		return api.DesktopSetupReadiness{}, &api.APIError{Status: http.StatusBadRequest, Message: "desktop mode must be view or control"}
	}
	if input.Target != nil && input.Target.Validate() != nil {
		return api.DesktopSetupReadiness{}, &api.APIError{Status: http.StatusBadRequest, Message: "desktop readiness requires an exact worker identity"}
	}

	if input.Provider != nil || input.Epoch != "" {
		if input.Target == nil || input.Provider == nil || input.Provider.Validate() != nil || !contract.ValidDesktopEpoch(input.Epoch) {
			return api.DesktopSetupReadiness{}, &api.APIError{
				Status: http.StatusBadRequest, Message: "desktop provider readiness requires an exact target, provider and epoch",
			}
		}
	}

	broker := contract.SetupReadiness{State: contract.ScopedSetupRequired, OperatorAction: "configure_scoped_client"}
	if state != "" {
		broker = remotecmd.ScopedSetupReadiness(ctx, state)
	}
	result := api.DesktopSetupReadiness{Broker: broker, Providers: []contract.DesktopCatalog{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if broker.State != contract.ScopedAccessReady {
		result.State = "scoped_access_required"
		result.OperatorAction = broker.OperatorAction
		return result, nil
	}

	client, err := remotecmd.OpenScopedClient(state)
	if err == nil {
		defer client.HTTP.CloseIdleConnections()
		var catalog []contract.DesktopCatalog
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		catalog, err = client.DesktopCatalog(probe)
		if err == nil {
			return desktopProviderReadiness(result, input, catalog), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result.State, result.OperatorAction = "discovery_unconfirmed", "check_broker_and_desktop_provider"
	return result, nil
}

func desktopProviderReadiness(result api.DesktopSetupReadiness, input api.DesktopSetupRequest, catalog []contract.DesktopCatalog) api.DesktopSetupReadiness {
	var viewAvailable bool
	for _, provider := range catalog {
		if !provider.View || input.Target != nil && provider.Target != *input.Target {
			continue
		}
		if input.Provider != nil && (provider.Provider != *input.Provider || provider.Epoch != input.Epoch) {
			continue
		}

		viewAvailable = true
		if input.Mode != "control" || provider.Input {
			result.Providers = append(result.Providers, provider)
		}
	}
	switch {
	case len(result.Providers) != 0:
		result.State = "ready"
	case viewAvailable:
		result.State, result.OperatorAction = "control_unavailable", "check_desktop_control_grant"
	default:
		result.State, result.OperatorAction = "provider_unavailable", "check_desktop_provider_and_view_grant"
	}
	return result
}
