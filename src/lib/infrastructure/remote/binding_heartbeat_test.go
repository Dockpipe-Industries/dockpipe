package remote

import (
	"slices"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func TestBindingGrantsSurviveOnlyMatchingTerminalHeartbeats(t *testing.T) {
	broker, _, worker, config, _, _, catalog := featureFixture(t)
	catalog.Roots[0].Terminal = true
	features := catalog
	features.WorkflowDelivery = true
	features.BindingGrants = []string{Hash("approved")}
	if err := worker.Call(t.Context(), "/v1/features-next", features, nil); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	epoch := broker.terminalState().epoch
	published := broker.features.catalogs[config.Node]
	broker.mutex.Unlock()

	heartbeat := contract.TerminalExchange{Schema: contract.TerminalVersion, Epoch: epoch, Catalog: catalog}
	if err := worker.Call(t.Context(), "/v1/terminal-worker", heartbeat, nil); err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	retained := broker.features.catalogs[config.Node]
	broker.mutex.Unlock()
	if !slices.Equal(retained.BindingGrants, features.BindingGrants) || !retained.ReceivedAt.Equal(published.ReceivedAt) {
		t.Fatal("terminal polling changed the worker's binding grants or extended their lifetime")
	}

	heartbeat.Catalog.Target.Generation = Hash("restarted")
	if err := worker.Call(t.Context(), "/v1/terminal-worker", heartbeat, nil); err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	retained = broker.features.catalogs[config.Node]
	broker.mutex.Unlock()
	if retained.Target != published.Target || !slices.Equal(retained.BindingGrants, published.BindingGrants) {
		t.Fatal("a different generation's cleanup heartbeat replaced current workflow discovery")
	}

	replacement := heartbeat.Catalog
	replacement.WorkflowDelivery = true
	if err := worker.Call(t.Context(), "/v1/features-next", replacement, nil); err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	restarted := broker.features.catalogs[config.Node]
	broker.mutex.Unlock()
	if restarted.Target != replacement.Target || len(restarted.BindingGrants) != 0 {
		t.Fatal("feature publication failed to replace the previous generation and its grants")
	}

	heartbeat.Catalog.WorkflowDelivery = true
	heartbeat.Catalog.BindingGrants = []string{Hash("unapproved")}
	if err := worker.Call(t.Context(), "/v1/terminal-worker", heartbeat, nil); err == nil {
		t.Fatal("terminal polling was allowed to advertise binding grants")
	}
}

func TestBindingHeartbeatCannotRefreshExpiredWorkflowDiscovery(t *testing.T) {
	broker, _, worker, config, _, _, catalog := featureFixture(t)
	features := catalog
	features.WorkflowDelivery = true
	features.BindingGrants = []string{Hash("approved")}
	if err := worker.Call(t.Context(), "/v1/features-next", features, nil); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	epoch := broker.terminalState().epoch
	features.ReceivedAt = time.Now().Add(-2 * contract.FeatureCatalogFreshness)
	broker.features.catalogs[config.Node] = features
	broker.mutex.Unlock()

	job := contract.Submission{Node: config.Node, Target: catalog.Target, BindingGrant: features.BindingGrants[0]}
	heartbeat := contract.TerminalExchange{Schema: contract.TerminalVersion, Epoch: epoch, Catalog: catalog}
	for range 2 {
		if err := worker.Call(t.Context(), "/v1/terminal-worker", heartbeat, nil); err != nil {
			t.Fatal(err)
		}
		broker.mutex.Lock()
		waiting := broker.awaitingWorkflowCatalog(job)
		available := broker.validateDeliveryTarget(job) == nil
		broker.mutex.Unlock()
		if !waiting || available {
			t.Fatal("terminal heartbeat treated as a workflow grant publication")
		}
	}

	if err := worker.Call(t.Context(), "/v1/features-next", features, nil); err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	if broker.awaitingWorkflowCatalog(job) || broker.validateDeliveryTarget(job) != nil {
		t.Fatal("fresh workflow publication did not restore eligibility")
	}
}
