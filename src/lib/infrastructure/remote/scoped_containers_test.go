package remote

import (
	"encoding/json"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/infrastructure/telemetry"
)

func TestScopedContainerOperationsAndInventory(t *testing.T) {
	allowed, other := Hash("allowed"), Hash("other")
	grants := []contract.AccessGrant{
		{Feature: "containers.read", Scope: "limit", Containers: []string{allowed}},
		{Feature: "containers.control", Scope: "limit", Containers: []string{allowed}},
	}

	for _, check := range []struct {
		action string
		access string
		input  featureContainerRequest
		allow  bool
	}{
		{"containers.snapshot", "read", featureContainerRequest{}, true},
		{"containers.logs", "read", featureContainerRequest{Kind: "container", Object: allowed}, true},
		{"containers.inspect", "read", featureContainerRequest{Kind: "container", Object: other}, false},
		{"containers.inspect", "read", featureContainerRequest{Kind: "network", Object: allowed}, false},
		{"containers.stop", "write", featureContainerRequest{Container: allowed}, true},
		{"containers.stop", "write", featureContainerRequest{Container: other}, false},
	} {
		payload, err := json.Marshal(check.input)
		if err != nil {
			t.Fatal(err)
		}
		request := contract.FeatureRequest{Action: check.action, Payload: payload}
		if containerFeatureAllowed(grants, request, check.access) != check.allow {
			t.Errorf("wrong decision for %s with %+v", check.action, check.input)
		}
	}

	source, destination, client := remoteidentityMustNew(t), remoteidentityMustNew(t), remoteidentityMustNew(t)
	member := contract.ConnectionMember{Node: "host", Fingerprint: remoteidentity.Fingerprint(destination.PublicKey)}
	broker := &Broker{state: BrokerState{
		Nodes: map[string]Enrollment{
			"phone": {MachineKey: source.PublicKey, TokenHash: Hash("phone")},
			"host":  {MachineKey: destination.PublicKey, TokenHash: Hash("host")},
		},
		AccessPolicy: &contract.AccessPolicy{Name: "network", Rules: []contract.AccessRule{{
			Source:      contract.ConnectionMember{Node: "phone", Fingerprint: remoteidentity.Fingerprint(source.PublicKey)},
			Destination: member, ClientKey: client.PublicKey, Grants: grants,
		}}},
	}}
	snapshot := telemetry.DockerSnapshot{
		Available: true, Containers: []telemetry.DockerContainer{{ID: allowed}, {ID: other}},
		Topology: []telemetry.DockerTopology{{ID: other}}, Networks: []telemetry.DockerNetwork{{ID: other}},
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	operation := contract.FeatureOperation{
		Request: contract.FeatureRequest{Action: "containers.snapshot", Target: contract.FeatureTarget{Node: member.Node, Fingerprint: member.Fingerprint}},
		Result:  &contract.FeatureResult{Status: "success", Payload: payload},
	}
	value, err := broker.containerFeatureReply(operation, client.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	var visible telemetry.DockerSnapshot
	filtered := value.(contract.FeatureOperation)
	if err := json.Unmarshal(filtered.Result.Payload, &visible); err != nil {
		t.Fatal(err)
	}
	if len(visible.Containers) != 1 || visible.Containers[0].ID != allowed || len(visible.Networks)+len(visible.Topology) != 0 {
		t.Fatal("limited container inventory exposed other resources")
	}
	if operation.Result == filtered.Result {
		t.Fatal("filter overwrote the original inventory")
	}
}

func TestScopedContainerTerminalDoesNotRequireInventoryGrant(t *testing.T) {
	container := Hash("allowed")
	catalog := contract.FeatureCatalog{
		Schema: contract.FeatureVersion, DockerRead: true, DockerExec: true, TerminalEpoch: Hash("epoch"),
		Target: contract.FeatureTarget{Node: "host", Fingerprint: Hash("host"), Generation: Hash("generation")},
	}
	grants := []contract.AccessGrant{{Feature: "terminal.container", Scope: "limit", Containers: []string{container}}}

	visible := scopedCatalog(catalog, grants, false)
	if visible.DockerRead || !visible.DockerExec || visible.TerminalEpoch != catalog.TerminalEpoch ||
		len(visible.ScopedTerminalContainers) != 1 || visible.ScopedTerminalContainers[0] != container {
		t.Fatalf("wrong advertised capabilities for a terminal-only grant: %+v", visible)
	}
	if err := visible.ValidateOperatorCatalog(); err != nil {
		t.Fatalf("operator rejected terminal-only capabilities: %v", err)
	}
	if err := visible.Validate(); err == nil {
		t.Fatal("a worker published container terminal capability without local Docker read access")
	}
}
