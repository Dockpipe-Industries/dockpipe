package application

import (
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPDesktopSetupProjectsModeAndExactTarget(t *testing.T) {
	view := contract.DesktopCatalog{Target: contract.FeatureTarget{Node: "viewer"}, View: true}
	control := contract.DesktopCatalog{Target: contract.FeatureTarget{Node: "controller"}, View: true, Input: true}
	catalog := []contract.DesktopCatalog{view, control}
	status := desktopProviderReadiness(api.DesktopSetupReadiness{}, api.DesktopSetupRequest{Mode: "control"}, catalog)
	if status.State != "ready" || len(status.Providers) != 1 || status.Providers[0].Target != control.Target {
		t.Fatalf("control readiness did not select only the control provider: %+v", status)
	}

	status = desktopProviderReadiness(api.DesktopSetupReadiness{},
		api.DesktopSetupRequest{Mode: "control", Target: &view.Target}, catalog)
	if status.State != "control_unavailable" || status.OperatorAction != "check_desktop_control_grant" || len(status.Providers) != 0 {
		t.Fatalf("view grant was mistaken for a control grant: %+v", status)
	}
}
