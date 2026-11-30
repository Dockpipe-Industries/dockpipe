package remote

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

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
	networks := make(map[string]struct{})
	for index := range 65 {
		networks["network-"+strconv.Itoa(index)] = struct{}{}
	}
	snapshot := telemetry.DockerSnapshot{
		Available: true, Containers: []telemetry.DockerContainer{{ID: allowed}, {ID: other}},
		Topology: []telemetry.DockerTopology{{ID: other, Networks: networks}},
		Networks: []telemetry.DockerNetwork{{ID: other}},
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

	receipt := contract.FeatureOperation{
		Request:          contract.FeatureRequest{Action: "containers.restart", Target: operation.Request.Target},
		RecoveryResource: allowed, ReceiptOnly: true,
	}
	if !broker.scopedMutationStatusAllowed(client.PublicKey, receipt) {
		t.Fatal("the captured, granted container was not readable from receipt metadata")
	}
	receipt.RecoveryResource = other
	if broker.scopedMutationStatusAllowed(client.PublicKey, receipt) {
		t.Fatal("the scoped status path accepted a container outside the current grant")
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

const scopedFeatureCancellationEnrollment = "feature cancellation enrollment fixture"

func scopedFeatureCancellationFixture(t *testing.T) (*Broker, *Client, *Client, contract.FeatureCatalog, remoteidentity.Identity, contract.AccessRule) {
	t.Helper()
	broker, admin, worker, _, _, _, catalog := featureFixture(t)
	source := remoteidentityMustNew(t)
	key := remoteidentityMustNew(t)
	token := Hash(scopedFeatureCancellationEnrollment)
	rule := contract.AccessRule{
		Source:      contract.ConnectionMember{Node: "phone", Fingerprint: remoteidentity.Fingerprint(source.PublicKey)},
		Destination: contract.ConnectionMember{Node: catalog.Target.Node, Fingerprint: catalog.Target.Fingerprint},
		ClientKey:   key.PublicKey, ClientTokenHash: Hash(token), Grants: []contract.AccessGrant{
			{Feature: "files.write", Roots: []string{"project"}},
			{Feature: "files.read", Roots: []string{"project"}},
		},
	}
	broker.mutex.Lock()
	broker.state.Nodes[rule.Source.Node] = Enrollment{MachineKey: source.PublicKey, TokenHash: Hash("phone worker fixture")}
	broker.state.AccessPolicy = &contract.AccessPolicy{Name: "feature-cancellation", Rules: []contract.AccessRule{rule}}
	err := broker.save()
	broker.mutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	return broker, scopedFeatureCancellationClient(t, broker, admin.Endpoint, key, token), worker, catalog, key, rule
}

func scopedFeatureCancellationClient(t *testing.T, broker *Broker, endpoint string, key remoteidentity.Identity, token string) *Client {
	t.Helper()
	client, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: endpoint, Token: token, MachineKey: key.PublicKey, MachinePrivateKey: key.PrivateKey,
		BrokerKey: broker.state.Identity.PublicKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.HTTP.CloseIdleConnections)

	var session ScopedSession
	if err := client.Call(t.Context(), ScopedSignInPath, struct{}{}, &session); err != nil || session.Token == "" {
		t.Fatalf("could not sign in the scoped test client: %v", err)
	}
	client.Token = session.Token

	return client
}

func assertFeatureCancellationFence(t *testing.T, operation contract.FeatureOperation, err error, request contract.FeatureRequest) {
	t.Helper()
	if err != nil || !operation.CancelledBeforeDispatch || !operation.CancelRequested || !operation.ReceiptOnly ||
		operation.Status != "cancelled" || operation.Result == nil || operation.Result.Status != "cancelled" ||
		!sameFeatureIntent(operation.Request, request) || len(operation.Request.Payload) != 0 || operation.Request.Nonce != "" {
		t.Fatalf("missing exact durable cancellation proof: %+v, %v", operation, err)
	}
}

func TestScopedFeatureCancellationFencesLateSubmitAcrossBrokerRestart(t *testing.T) {
	broker, client, worker, catalog, key, rule := scopedFeatureCancellationFixture(t)
	request := fileFeatureRequest(t, catalog, "create")
	operation, err := client.CancelFeatureIntent(t.Context(), request)
	assertFeatureCancellationFence(t, operation, err, request)

	operation, err = client.SubmitFeature(t.Context(), request)
	assertFeatureCancellationFence(t, operation, err, request)
	var assignment *contract.FeatureAssignment
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, &assignment); err != nil || assignment != nil {
		t.Fatalf("the fenced intent reached the worker: %+v, %v", assignment, err)
	}
	for _, change := range []func(*contract.FeatureRequest){
		func(request *contract.FeatureRequest) { request.Deadline = request.Deadline.Add(time.Second) },
		func(request *contract.FeatureRequest) { request.Target.Generation = Hash("another worker lifetime") },
		func(request *contract.FeatureRequest) { request.Payload = json.RawMessage(`{"action":"delete"}`) },
	} {
		changed := request
		change(&changed)
		if err := client.Call(t.Context(), "/v1/features-cancel", changed, nil); err == nil {
			t.Fatal("changed intent reused an earlier cancellation proof")
		}
	}

	restarted, err := NewBroker(filepath.Dir(broker.path))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(restarted)
	t.Cleanup(server.Close)
	refreshed := scopedFeatureCancellationClient(t, restarted, server.URL, key, Hash(scopedFeatureCancellationEnrollment))
	operation, err = refreshed.CancelFeatureIntent(t.Context(), request)
	assertFeatureCancellationFence(t, operation, err, request)

	rotatedToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	replacementToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	replacement := remoteidentityMustNew(t)
	rule.ClientTokenHash = Hash(rotatedToken)
	replacementRule := rule
	replacementRule.ClientKey = replacement.PublicKey
	replacementRule.ClientTokenHash = Hash(replacementToken)
	restarted.mutex.Lock()
	restarted.state.AccessPolicy.Rules = []contract.AccessRule{rule, replacementRule}
	restarted.revokeScopedConnections()
	restarted.mutex.Unlock()

	reenrolled := scopedFeatureCancellationClient(t, restarted, server.URL, key, rotatedToken)
	if _, err := reenrolled.CancelFeatureIntent(t.Context(), request); !IsAccessDenied(err) {
		t.Fatalf("a replacement enrollment on the same key could read the old proof: %v", err)
	}

	other := scopedFeatureCancellationClient(t, restarted, server.URL, replacement, replacementToken)
	if _, err := other.CancelFeatureIntent(t.Context(), request); !IsAccessDenied(err) {
		t.Fatalf("a different enrollment could read the first enrollment's proof: %v", err)
	}
	if _, err := other.SubmitFeature(t.Context(), request); !IsAccessDenied(err) {
		t.Fatalf("a different enrollment could occupy a fenced identity: %v", err)
	}
}

func TestScopedFeatureCancellationPreservesDispatchAndCapacityBoundaries(t *testing.T) {
	broker, client, worker, catalog, _, _ := scopedFeatureCancellationFixture(t)
	queued := fileFeatureRequest(t, catalog, "create")
	if operation, err := client.SubmitFeature(t.Context(), queued); err != nil || operation.Status != "queued" {
		t.Fatalf("could not queue test operation: %+v, %v", operation, err)
	}
	operation, err := client.CancelFeatureIntent(t.Context(), queued)
	assertFeatureCancellationFence(t, operation, err, queued)

	running := fileFeatureRequest(t, catalog, "create")
	if _, err := client.SubmitFeature(t.Context(), running); err != nil {
		t.Fatal(err)
	}
	var assignment *contract.FeatureAssignment
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, &assignment); err != nil ||
		assignment == nil || assignment.Request.ID != running.ID {
		t.Fatalf("test operation was not dispatched: %+v, %v", assignment, err)
	}
	operation, err = client.CancelFeatureIntent(t.Context(), running)
	if err != nil || operation.Status != "running" || !operation.CancelRequested || operation.CancelledBeforeDispatch {
		t.Fatalf("a running operation was incorrectly certified as unstarted: %+v, %v", operation, err)
	}

	expired := fileFeatureRequest(t, catalog, "create")
	expired.Deadline = time.Now().UTC().Add(-time.Second)
	expired.ID, _ = expired.Digest()
	if operation, err := client.CancelFeatureIntent(t.Context(), expired); err == nil || operation.CancelledBeforeDispatch {
		t.Fatalf("expired absence was incorrectly certified as cancellation: %+v, %v", operation, err)
	}

	var extraOwners []string
	broker.mutex.Lock()
	for index := 1; index < maxFeatureCancelFences; index++ {
		id := Hash("fixture cancellation " + strconv.Itoa(index))
		broker.features.cancelOwners[id] = Hash("unrelated enrollment")
		extraOwners = append(extraOwners, id)
	}
	broker.mutex.Unlock()

	if operation, err := client.CancelFeatureIntent(t.Context(), fileFeatureRequest(t, catalog, "create")); err == nil || operation.CancelledBeforeDispatch {
		t.Fatalf("the broker-wide fence limit admitted another cancellation: %+v, %v", operation, err)
	}
	operation, err = client.CancelFeatureIntent(t.Context(), queued)
	assertFeatureCancellationFence(t, operation, err, queued)

	broker.mutex.Lock()
	for _, id := range extraOwners {
		delete(broker.features.cancelOwners, id)
	}
	broker.mutex.Unlock()

	for range maxFeatureCancelFencesPerEnrollment - 1 {
		request := fileFeatureRequest(t, catalog, "create")
		operation, err := client.CancelFeatureIntent(t.Context(), request)
		assertFeatureCancellationFence(t, operation, err, request)
	}
	newIntent := fileFeatureRequest(t, catalog, "create")
	if _, err := client.CancelFeatureIntent(t.Context(), newIntent); err == nil {
		t.Fatal("the scoped enrollment exceeded its cancellation fence limit")
	}
	operation, err = client.CancelFeatureIntent(t.Context(), queued)
	assertFeatureCancellationFence(t, operation, err, queued)

	broker.mutex.Lock()
	count := len(broker.features.cancelOwners)
	broker.mutex.Unlock()
	if count != maxFeatureCancelFencesPerEnrollment {
		t.Fatalf("idempotent retry changed the quota count: %d", count)
	}
}

func TestScopedFeatureCancellationUsesOnlyExactReferenceAfterAuthenticatedConflict(t *testing.T) {
	_, client, _, catalog, _, _ := scopedFeatureCancellationFixture(t)
	expired := fileFeatureRequest(t, catalog, "create")
	expired.Deadline = time.Now().UTC().Add(-time.Second)
	expired.ID, _ = expired.Digest()

	underlying := client.HTTP.Transport
	var cancellations int
	client.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/features-cancel" {
			cancellations++
			if cancellations == 2 {
				body, err := request.GetBody()
				if err != nil {
					t.Fatal(err)
				}
				defer body.Close()

				payload, err := io.ReadAll(body)
				if err != nil {
					t.Fatal(err)
				}
				var reference contract.FeatureReference
				if err := Decode(payload, &reference); err != nil || reference != expired.Reference() {
					t.Fatalf("compatibility cancellation used a different reference: %+v, %v", reference, err)
				}
			}
		}
		return underlying.RoundTrip(request)
	})

	operation, err := client.CancelFeatureIntent(t.Context(), expired)
	var rejected *HTTPError
	if !errors.As(err, &rejected) || !rejected.authenticated || rejected.StatusCode != http.StatusConflict ||
		operation.CancelledBeforeDispatch || cancellations != 2 {
		t.Fatalf("compatibility cancellation changed the original outcome: %+v, %v (attempts: %d)", operation, err, cancellations)
	}
}

func TestScopedFeatureCancellationDoesNotCertifyFailedPersistence(t *testing.T) {
	broker, client, _, catalog, _, _ := scopedFeatureCancellationFixture(t)
	if err := os.Mkdir(filepath.Join(filepath.Dir(broker.path), "feature-operations.json"), 0700); err != nil {
		t.Fatal(err)
	}

	request := fileFeatureRequest(t, catalog, "create")
	operation, err := client.CancelFeatureIntent(t.Context(), request)
	if err == nil || operation.CancelledBeforeDispatch {
		t.Fatalf("failed persistence returned cancellation proof: %+v, %v", operation, err)
	}
	if _, err := client.SubmitFeature(t.Context(), request); err == nil || errors.Is(err, errAccessDenied) {
		t.Fatalf("the broker continued normal admission after a durability failure: %v", err)
	}
}

func TestScopedFeatureCancellationCutoffSurvivesClockRollbackAndRestart(t *testing.T) {
	broker, client, worker, catalog, key, _ := scopedFeatureCancellationFixture(t)
	request := fileFeatureRequest(t, catalog, "create")
	operation, err := client.CancelFeatureIntent(t.Context(), request)
	assertFeatureCancellationFence(t, operation, err, request)

	// Reclaim at the original deadline while the actual wall clock remains
	// earlier and would otherwise admit the original request.
	broker.mutex.Lock()
	broker.reclaimFeatures(request.Deadline)
	_, stillLive := broker.features.state.Operations[request.ID]
	cutoff := broker.features.cancellationReplayThrough
	broker.mutex.Unlock()
	if stillLive || !cutoff.Equal(request.Deadline) {
		t.Fatalf("reclamation did not retain the exact deadline: live=%t cutoff=%v", stillLive, cutoff)
	}
	if _, err := client.SubmitFeature(t.Context(), request); err == nil {
		t.Fatal("the live broker admitted a retired intent after clock rollback")
	}

	unpublished, err := NewBroker(filepath.Dir(broker.path))
	if err != nil {
		t.Fatal(err)
	}
	unpublishedServer := httptest.NewServer(unpublished)
	t.Cleanup(unpublishedServer.Close)
	before := scopedFeatureCancellationClient(t, unpublished, unpublishedServer.URL, key, Hash(scopedFeatureCancellationEnrollment))
	operation, err = before.SubmitFeature(t.Context(), request)
	assertFeatureCancellationFence(t, operation, err, request)

	read := fileFeatureRequest(t, catalog, "list")
	read.Deadline = request.Deadline
	read.ID, _ = read.Digest()
	if operation, err := client.SubmitFeature(t.Context(), read); err != nil || operation.Status != "queued" {
		t.Fatalf("a write cancellation cutoff blocked read admission: %+v, %v", operation, err)
	}
	later := fileFeatureRequest(t, catalog, "create")
	later.Deadline = request.Deadline.Add(time.Second)
	later.ID, _ = later.Digest()
	if operation, err := client.SubmitFeature(t.Context(), later); err != nil || operation.Status != "queued" {
		t.Fatalf("an unrelated later mutation did not publish the cutoff: %+v, %v", operation, err)
	}

	published, err := NewBroker(filepath.Dir(broker.path))
	if err != nil {
		t.Fatal(err)
	}
	if _, stillLive := published.features.state.Operations[request.ID]; stillLive ||
		!published.features.cancellationReplayThrough.Equal(request.Deadline) {
		t.Fatal("the durable cutoff and fence retirement were not published together")
	}
	publishedServer := httptest.NewServer(published)
	t.Cleanup(publishedServer.Close)
	after := scopedFeatureCancellationClient(t, published, publishedServer.URL, key, Hash(scopedFeatureCancellationEnrollment))
	restartedWorker, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: publishedServer.URL, Token: worker.Token, MachineKey: worker.Identity.PublicKey,
		MachinePrivateKey: worker.Identity.PrivateKey, BrokerKey: worker.BrokerKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restartedWorker.HTTP.CloseIdleConnections)
	if err := restartedWorker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := after.SubmitFeature(t.Context(), request); err == nil {
		t.Fatal("the restarted broker admitted a retired intent after clock rollback")
	}
	if operation, err := after.CancelFeatureIntent(t.Context(), request); err == nil || operation.CancelledBeforeDispatch {
		t.Fatalf("reclaimed absence falsely became a fresh cancellation proof: %+v, %v", operation, err)
	}
}

func TestScopedMutationReceiptOwnerDoesNotRenewOrCancelAfterSignIn(t *testing.T) {
	broker, original, worker, catalog, key, rule := scopedFeatureCancellationFixture(t)
	request := fileFeatureRequest(t, catalog, "create")
	if _, err := original.SubmitFeature(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	var assignment *contract.FeatureAssignment
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, &assignment); err != nil ||
		assignment == nil || assignment.Request.ID != request.ID {
		t.Fatalf("could not dispatch test mutation: %+v, %v", assignment, err)
	}

	refreshed := scopedFeatureCancellationClient(t, broker, original.Endpoint, key, Hash(scopedFeatureCancellationEnrollment))
	status, err := refreshed.FeatureStatusReference(t.Context(), request.Reference(), request.Action)
	if err != nil || status.Status != "running" || !status.ReceiptOnly ||
		len(status.Request.Payload) != 0 || status.Request.Nonce != "" {
		t.Fatalf("same enrollment did not receive metadata-only status: %+v, %v", status, err)
	}
	if err := refreshed.CancelFeature(t.Context(), request.Reference()); !IsAccessDenied(err) {
		t.Fatalf("same enrollment under a new session could cancel the original invocation: %v", err)
	}
	if _, err := refreshed.CancelFeatureIntent(t.Context(), request); !IsAccessDenied(err) {
		t.Fatalf("same enrollment under a new session could cancel the original intent: %v", err)
	}
	broker.mutex.Lock()
	_, readRecreatedAdmission := broker.features.admissions[request.ID]
	broker.mutex.Unlock()
	if readRecreatedAdmission {
		t.Fatal("metadata status restored the execution admission revoked at sign-in")
	}

	result := contract.FeatureResult{Status: "success", Payload: json.RawMessage("{\"private_result\":\"fixture\"}")}
	completion := contract.FeatureCompletion{Reference: request.Reference(), Result: result,
		Deadline: request.Deadline, ResultDigest: featureResultDigest(&result)}
	if err := worker.Call(t.Context(), "/v1/features-result", completion, nil); err != nil {
		t.Fatal(err)
	}

	historical := fileFeatureRequest(t, catalog, "create")
	broker.mutex.Lock()
	err = broker.storeFeature(contract.FeatureOperation{Request: historical, Status: "success", Result: &result})
	broker.mutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBroker(filepath.Dir(broker.path))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(restarted)
	t.Cleanup(server.Close)
	owner := scopedFeatureCancellationClient(t, restarted, server.URL, key, Hash(scopedFeatureCancellationEnrollment))
	status, err = owner.FeatureStatusReference(t.Context(), request.Reference(), request.Action)
	if err != nil || status.Status != "success" || !status.ReceiptOnly || status.Result == nil ||
		len(status.Result.Payload) != 0 || len(status.Request.Payload) != 0 || status.Request.Nonce != "" {
		t.Fatalf("durable receipt lost its outcome or exposed a payload: %+v, %v", status, err)
	}
	if _, err := owner.FeatureStatusReference(t.Context(), historical.Reference(), historical.Action); !IsAccessDenied(err) {
		t.Fatalf("a new session adopted a historical ownerless receipt: %v", err)
	}
	wrong := request.Reference()
	wrong.Target.Generation = Hash("another target generation")
	if _, err := owner.FeatureStatusReference(t.Context(), wrong, request.Action); !IsAccessDenied(err) {
		t.Fatalf("receipt lookup accepted a different worker generation: %v", err)
	}

	restarted.mutex.Lock()
	restarted.state.AccessPolicy.Rules[0].Grants = []contract.AccessGrant{{Feature: "files.read", Roots: []string{"project"}}}
	restarted.mutex.Unlock()
	if _, err := owner.FeatureStatusReference(t.Context(), request.Reference(), request.Action); !IsAccessDenied(err) {
		t.Fatalf("receipt lookup ignored the revoked write grant: %v", err)
	}

	replacementToken := Hash("replacement scoped feature receipt enrollment")
	rule.ClientTokenHash = Hash(replacementToken)
	restarted.mutex.Lock()
	restarted.state.AccessPolicy.Rules[0] = rule
	restarted.revokeScopedConnections()
	restarted.mutex.Unlock()
	replacement := scopedFeatureCancellationClient(t, restarted, server.URL, key, replacementToken)
	if _, err := replacement.FeatureStatusReference(t.Context(), request.Reference(), request.Action); !IsAccessDenied(err) {
		t.Fatalf("replacement enrollment could identify a receipt created by the old owner: %v", err)
	}
}
