package remote

import (
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/telemetry"
)

func TestPersistentGuestEnrollment(t *testing.T) {
	root, broker, _, _ := testBroker(t)
	broker.state.Nodes["host"] = Enrollment{
		MachineKey: remoteidentityMustNew(t).PublicKey,
		TokenHash:  Hash("host"),
	}
	request := contract.GuestGrantRequest{
		Host: "host", Run: "ci", Guests: 1, LifetimeSeconds: 60, PersistentNode: "ci-builder",
	}

	for _, node := range []string{"other-builder", "ci-"} {
		invalid := request
		invalid.PersistentNode = node
		if _, err := archiveOperator(broker, "/v1/guest-grant", invalid); err == nil {
			t.Fatalf("accepted malformed persistent node %q", node)
		}
	}

	multiple := request
	multiple.Guests = 2
	if _, err := archiveOperator(broker, "/v1/guest-grant", multiple); err == nil {
		t.Fatal("authorized multiple persistent identities")
	}

	response, err := archiveOperator(broker, "/v1/guest-grant", request)
	if err != nil {
		t.Fatal(err)
	}
	grant := response.(contract.GuestGrantReceipt)
	if grant.PersistentNode != request.PersistentNode {
		t.Fatal("receipt lost persistent scope")
	}

	disposable := request
	disposable.PersistentNode = ""
	if _, err := archiveOperator(broker, "/v1/guest-grant", disposable); err == nil {
		t.Fatal("retry silently changed the grant lifetime policy")
	}

	claim := func(node string, persistent bool) contract.GuestEnrollmentRequest {
		t.Helper()
		guest := remoteidentityMustNew(t)
		binding := contract.GuestEnrollment{
			Grant: grant.ID, Node: node, Persistent: persistent,
			PublicKey: guest.PublicKey, TokenHash: Hash(guest.PublicKey),
		}
		proof, err := guest.Sign(binding.ProofMessage(grant.BrokerKey))
		if err != nil {
			t.Fatal(err)
		}
		return contract.GuestEnrollmentRequest{GuestEnrollment: binding, Proof: proof}
	}

	node := request.PersistentNode
	unsigned := claim(node, false)
	tampered := unsigned
	tampered.Persistent = true
	for _, invalid := range []contract.GuestEnrollmentRequest{unsigned, tampered, claim("ci-other", true)} {
		if _, err := broker.enrollGuest("host", marshal(t, invalid)); err == nil {
			t.Fatal("accepted a claim outside the signed grant scope")
		}
	}

	original := broker.state.GuestGrants[grant.ID]
	expired := original
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	broker.state.GuestGrants[grant.ID] = expired
	body := marshal(t, claim(node, true))
	if _, err := broker.enrollGuest("host", body); err == nil {
		t.Fatal("expired grant admitted a new identity")
	}

	broker.state.GuestGrants[grant.ID] = original
	receipt, err := broker.enrollGuest("host", body)
	if err != nil || !receipt.(contract.GuestEnrollmentReceipt).Persistent {
		t.Fatalf("persistent enrollment failed: %v", err)
	}
	consumed := broker.state.GuestGrants[grant.ID]
	consumed.ExpiresAt = expired.ExpiresAt
	broker.state.GuestGrants[grant.ID] = consumed
	if err := broker.save(); err != nil {
		t.Fatal(err)
	}

	restarted, err := NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.enrollGuest("host", body); err != nil {
		t.Fatalf("lost existing identity after restart: %v", err)
	}
	if _, err := restarted.enrollGuest("host", marshal(t, claim(node, true))); err == nil {
		t.Fatal("replacement guest inherited the original grant")
	}
	retry, err := archiveOperator(restarted, "/v1/guest-grant", request)
	if err != nil || retry.(contract.GuestGrantReceipt).ID != grant.ID {
		t.Fatalf("active grant reclaimed after restart: %v", err)
	}

	enrollment := restarted.state.Nodes[node]
	if _, err := restarted.machineOperation(node, enrollment, "/v1/guest-enroll", body); err == nil {
		t.Fatal("guest could delegate enrollment")
	}

	free := uint64(17 << 30)
	sample := marshal(t, MachineSnapshot{
		Schema: MonitoringSchema, Node: node, State: "live",
		Execution: &telemetry.Snapshot{
			Schema: telemetry.Schema,
			System: &telemetry.SystemResources{DiskAvailable: &free},
		},
	})
	if _, err := restarted.machineOperation(node, enrollment, "/v1/monitor-publish", sample); err != nil {
		t.Fatal(err)
	}
	query := marshal(t, map[string]string{"node": node})
	status, err := restarted.guestStatus(query)
	if err != nil || !status.Persistent || status.State != "active" || status.Host != "host" {
		t.Fatalf("unexpected persistent status: %+v, %v", status, err)
	}

	observation := MonitoringRequest{Node: node}
	snapshot, err := restarted.observeMachine(observation)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Execution == nil || snapshot.Execution.System == nil || snapshot.Execution.System.DiskAvailable == nil ||
		*snapshot.Execution.System.DiskAvailable != free {
		t.Fatal("guest disk availability lost")
	}

	if _, err := archiveOperator(restarted, "/v1/revoke", map[string]string{"id": "host"}); err != nil {
		t.Fatal(err)
	}
	status, err = restarted.guestStatus(query)
	if err != nil || status.State != "host_inactive" {
		t.Fatalf("expected inactive host: %+v, %v", status, err)
	}
	if _, err := restarted.observeMachine(observation); err == nil {
		t.Fatal("returned cached guest data after host revocation")
	}
	if _, err := restarted.machineOperation(node, enrollment, "/v1/monitor-publish", sample); err == nil {
		t.Fatal("revoked host retained guest access")
	}
}

func TestPersistentGuestReplacement(t *testing.T) {
	for _, action := range []string{"revoke", "release"} {
		t.Run(action, func(t *testing.T) {
			root, broker, _, _ := testBroker(t)
			broker.state.Nodes["host"] = Enrollment{
				MachineKey: remoteidentityMustNew(t).PublicKey,
				TokenHash:  Hash("host"),
			}
			request := contract.GuestGrantRequest{
				Host: "host", Run: "ci", Guests: 1, LifetimeSeconds: 60, PersistentNode: "ci-builder",
			}
			response, err := archiveOperator(broker, "/v1/guest-grant", request)
			if err != nil {
				t.Fatal(err)
			}

			grant := response.(contract.GuestGrantReceipt)
			node := request.PersistentNode
			claim := signedPersistentGuest(t, grant)
			if _, err := broker.enrollGuest("host", claim); err != nil {
				t.Fatal(err)
			}

			stored := broker.state.GuestGrants[grant.ID]
			stored.ExpiresAt = time.Now().Add(-time.Minute)
			broker.state.GuestGrants[grant.ID] = stored
			bundle := contract.Bundle{
				WorkflowFile: "config.yml",
				Files:        []contract.BundleFile{{Path: "config.yml", Data: []byte("name: fixture\nsteps: []\n")}},
			}
			digest, err := bundle.Digest()
			if err != nil {
				t.Fatal(err)
			}

			submit := contract.SubmitRequest{
				Submission: contract.Submission{ID: "queued", Node: node, BundleHash: digest},
				Bundle:     &bundle,
			}
			if _, err := archiveOperator(broker, "/v1/submit", submit); err != nil {
				t.Fatal(err)
			}

			expectedState := "revoked"
			if action == "release" {
				expectedState = "grant_missing"
				_, err = archiveOperator(broker, "/v1/guest-grant-revoke", map[string]string{"id": grant.ID})
			} else {
				_, err = archiveOperator(broker, "/v1/revoke", map[string]string{"id": node})
			}
			if err != nil {
				t.Fatal(err)
			}

			restarted, err := NewBroker(root)
			if err != nil {
				t.Fatal(err)
			}

			query := marshal(t, map[string]string{"node": node})
			status, err := restarted.guestStatus(query)
			if err != nil || !status.Persistent || status.State != expectedState {
				t.Fatalf("unexpected retained status: %+v, %v", status, err)
			}
			if _, err := archiveOperator(restarted, "/v1/guest-grant", request); err == nil {
				t.Fatal("returned a grant while the old guest had unresolved work")
			}

			if _, err := archiveOperator(restarted, "/v1/cancel", map[string]string{"id": submit.ID}); err != nil {
				t.Fatal(err)
			}

			replacement, err := archiveOperator(restarted, "/v1/guest-grant", request)
			if err != nil {
				t.Fatal(err)
			}
			fresh := replacement.(contract.GuestGrantReceipt)
			if fresh.ID == grant.ID {
				t.Fatal("reused a retired grant")
			}
			if _, err := restarted.enrollGuest("host", claim); err == nil {
				t.Fatal("accepted the retired claim")
			}
			if _, err := restarted.enrollGuest("host", signedPersistentGuest(t, fresh)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func signedPersistentGuest(t *testing.T, grant contract.GuestGrantReceipt) []byte {
	t.Helper()

	guest := remoteidentityMustNew(t)
	claim := contract.GuestEnrollment{
		Grant: grant.ID, Node: grant.PersistentNode, Persistent: true,
		PublicKey: guest.PublicKey, TokenHash: Hash(guest.PublicKey),
	}
	proof, err := guest.Sign(claim.ProofMessage(grant.BrokerKey))
	if err != nil {
		t.Fatal(err)
	}

	return marshal(t, contract.GuestEnrollmentRequest{GuestEnrollment: claim, Proof: proof})
}
