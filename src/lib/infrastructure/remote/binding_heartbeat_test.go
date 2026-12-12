package remote

import (
	"slices"
	"testing"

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
	restarted := broker.features.catalogs[config.Node]
	broker.mutex.Unlock()
	if len(restarted.BindingGrants) != 0 {
		t.Fatal("terminal polling restored binding grants after restart")
	}

	heartbeat.Catalog.WorkflowDelivery = true
	heartbeat.Catalog.BindingGrants = []string{Hash("unapproved")}
	if err := worker.Call(t.Context(), "/v1/terminal-worker", heartbeat, nil); err == nil {
		t.Fatal("terminal polling was allowed to advertise binding grants")
	}
}
