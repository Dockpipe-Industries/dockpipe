package remote

import (
	"context"
	"errors"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func (supervisor *EdgeSupervisor) verifyPublic(ctx context.Context) error {
	if err := supervisor.public(ctx, supervisor.base.Endpoint); err != nil {
		return err
	}

	supervisor.mutex.Lock()
	supervisor.lastVerified = supervisor.now().UTC()
	supervisor.mutex.Unlock()
	return nil
}

// The signed HTTPS challenge returns through this same broker. Release the
// broker lock during I/O so that its proof handler and workers can proceed.
func (broker *Broker) verifyTunnelUnlocked(ctx context.Context, supervisor *EdgeSupervisor) error {
	broker.mutex.Unlock()
	defer broker.mutex.Lock()
	return supervisor.verifyPublic(ctx)
}

func (broker *Broker) tunnelHealth(ctx context.Context, raw []byte, admission operatorAdmission) (contract.TunnelHealth, error) {
	var health contract.TunnelHealth
	if err := Decode(raw, &struct{}{}); err != nil {
		return health, err
	}

	supervisor := broker.edge
	if supervisor == nil {
		health.Connector = "unconfigured"
		health.Public = "unknown"
	} else {
		probeErr := broker.verifyTunnelUnlocked(ctx, supervisor)
		if err := ctx.Err(); err != nil {
			return health, err
		}
		if broker.poisoned || broker.edge != supervisor {
			return health, errors.New("broker changed during tunnel inspection")
		}
		if err := broker.security.CheckAdmission(admission); err != nil {
			return health, err
		}

		health = supervisor.connectorHealth()
		health.Public = "verified"
		if probeErr != nil {
			health.Public = "failed"
			health.Failure = strings.TrimSpace(probeErr.Error() + ". " + health.Failure)
		}

		if health.CanRecover && broker.hasUnresolvedJobs() {
			health.CanRecover = false
			health.Failure += " Active jobs block connector replacement."
		}
	}

	for _, catalog := range broker.features.catalogs {
		if broker.featureCatalogCurrent(catalog) {
			health.LiveWorkers++
		}
	}
	return health, nil
}

func (supervisor *EdgeSupervisor) connectorHealth() contract.TunnelHealth {
	supervisor.mutex.Lock()
	defer supervisor.mutex.Unlock()

	var health contract.TunnelHealth
	if !supervisor.lastVerified.IsZero() {
		health.LastVerified = supervisor.lastVerified.Format(time.RFC3339)
	}

	// The actor may be replacing its child during an active phase. Consult
	// the handle only once its settled phase has been published under mutex.
	if supervisor.poisoned {
		health.Connector = "unknown"
		health.Failure = "Connector journal requires local inspection."
		return health
	}
	journal := supervisor.journal
	switch journal.Result.Status {
	case "accepted", "activating", "recovering":
		health.Connector = journal.Result.Status
		return health
	}

	if supervisor.current != nil && supervisor.current.alive() {
		health.Connector = "running"
		if !supervisor.unavailableSince.IsZero() {
			health.Failure = supervisor.observedStatus().Message
		}
		if journal.Result.Status == "failed" {
			health.Failure = "Connector activation or health checks failed. Inspect the running process before recovery."
		}
		return health
	}

	health.Connector = "stopped"
	health.Failure = "No supervised connector is running."
	if journal.Result.Status == "failed" {
		health.Connector = "failed"
		health.CanRecover = journal.CutoverStarted && supervisor.baseline.Digest != "" && supervisor.ctx.Err() == nil
	}
	return health
}
