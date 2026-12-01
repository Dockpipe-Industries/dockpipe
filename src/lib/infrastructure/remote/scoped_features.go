package remote

import (
	"slices"

	contract "dockpipe/src/lib/domain/remote"
)

func (b *Broker) scopedDesktopAllowed(admission operatorAdmission, target contract.FeatureTarget, mode string) bool {
	if admission.scopedClient == "" {
		return true
	}
	grants := b.accessGrants(admission.scopedClient, target.Node, target.Fingerprint)
	return hasAccess(grants, "desktop.view", "") &&
		(mode != "control" || hasAccess(grants, "desktop.control", ""))
}

func (b *Broker) desktopAdministratorAllowed(admission operatorAdmission, target contract.FeatureTarget) bool {
	if admission.scopedClient == "" {
		return true
	}

	return b.scopedDesktopAllowed(admission, target, "control") &&
		hasAccess(b.accessGrants(admission.scopedClient, target.Node, target.Fingerprint), "desktop.administrator-input", "")
}

func (b *Broker) scopedTerminalAllowed(admission operatorAdmission, request contract.TerminalOpen) bool {
	if admission.scopedClient == "" {
		return true
	}
	grants := b.accessGrants(admission.scopedClient, request.Target.Node, request.Target.Fingerprint)
	if request.Container == "" {
		if request.Restricted {
			return hasAccess(grants, "terminal.restricted", request.Root)
		}
		return hasAccess(grants, "terminal.host", request.Root)
	}
	return slices.ContainsFunc(grants, func(grant contract.AccessGrant) bool {
		return grant.Feature == "terminal.container" && grant.AllowsContainer(request.Container)
	})
}

func (b *Broker) scopedNetworkAllowed(admission operatorAdmission, target contract.FeatureTarget, address string) bool {
	if admission.scopedClient == "" {
		return true
	}
	grants := b.accessGrants(admission.scopedClient, target.Node, target.Fingerprint)
	return slices.ContainsFunc(grants, func(grant contract.AccessGrant) bool {
		return grant.Feature == "browser.connect" && (address == "" || grant.AllowsAddress(address))
	})
}

func (b *Broker) scopedObservation(client string, raw []byte) (any, error) {
	var request MonitoringRequest
	if Decode(raw, &request) != nil {
		return nil, errAccessDenied
	}
	grants := b.accessGrants(client, request.Node, request.Fingerprint)
	system := hasAccess(grants, "monitoring.system", "")
	containers := hasAccess(grants, "monitoring.containers", "")
	if !system && !containers {
		return nil, errAccessDenied
	}

	snapshot, err := b.observeMachine(request)
	if err != nil {
		return nil, err
	}
	if !system {
		snapshot.Execution = nil
	}
	if !containers {
		snapshot.Docker = nil
	}
	return snapshot, nil
}
