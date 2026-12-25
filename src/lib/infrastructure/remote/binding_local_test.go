package remote

import (
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestLocalBindingIsolation(t *testing.T) {
	base := contract.WorkerConfig{
		Endpoint: "http://127.0.0.1:8310", LocalBindingOwner: "1000",
		Delivery:      &contract.DeliveryPermission{TimeoutSeconds: 10},
		BindingGrants: []string{Hash("grant")}, MachineKey: "machine", BrokerKey: "broker",
	}
	worker := securityOwner{id: "1001"}
	audience, err := localBindingWorker(base, worker)
	if err != nil || audience != localBindingAudience(base.BrokerKey, base.MachineKey, "1000") {
		t.Fatal("isolated loopback worker unavailable", err)
	}

	for _, owner := range []string{"1000", "", "0", "S-1-5-18"} {
		if _, err := localBindingWorker(base, securityOwner{id: owner}); err == nil {
			t.Fatalf("unsafe account %q accepted", owner)
		}
	}

	for _, change := range []func(*contract.WorkerConfig){
		func(c *contract.WorkerConfig) { c.Endpoint = "https://worker.example" },
		func(c *contract.WorkerConfig) { c.Endpoint = "http://localhost:1234" },
		func(c *contract.WorkerConfig) { c.Features = true },
		func(c *contract.WorkerConfig) { c.LocalBindingOwner = "" },
		func(c *contract.WorkerConfig) { c.Delivery = nil },
		func(c *contract.WorkerConfig) { c.GuestGrant = "guest" },
		func(c *contract.WorkerConfig) { c.BindingGrants = nil },
		func(c *contract.WorkerConfig) { c.Profiles = map[string]contract.Profile{"any": {}} },
	} {
		config := base
		change(&config)
		if _, err := localBindingWorker(config, worker); err == nil {
			t.Fatal("unsafe worker accepted")
		}
	}

	base.LocalBindingOwner = "S-1-5-21-100"
	if _, err := localBindingWorker(base, securityOwner{id: "s-1-5-21-100"}); err == nil {
		t.Fatal("same SID accepted")
	}
}
