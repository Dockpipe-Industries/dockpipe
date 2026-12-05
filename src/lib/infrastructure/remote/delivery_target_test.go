package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestWorkflowOnlyDiscoveryRetainsOlderBrokerCatalog(t *testing.T) {
	peer := contract.FeatureCatalog{
		Schema: contract.FeatureVersion,
		Target: contract.FeatureTarget{Node: "older-worker", Fingerprint: strings.Repeat("a", 64), Generation: strings.Repeat("b", 64)},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Schema string `json:"schema"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil || request.Schema != contract.FeatureVersion {
			http.Error(w, "remote operation rejected", http.StatusConflict)
			return
		}
		_ = json.NewEncoder(w).Encode([]contract.FeatureCatalog{peer})
	}))
	defer server.Close()

	client, err := NewClient(server.URL, strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	peers, err := client.FeatureCatalog(context.Background())
	if err != nil || len(peers) != 1 || peers[0].Target.Node != "older-worker" || peers[0].WorkflowOnly {
		t.Fatalf("older broker catalog was lost: %v %v", peers, err)
	}
}

func TestFeatureCatalogProjectsWorkflowFieldsOnlyOnOptIn(t *testing.T) {
	_, admin, worker, _, _, _, catalog := featureFixture(t)
	catalog.WorkflowDelivery = true
	catalog.WorkflowProfiles = []string{"release"}
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	var legacy []map[string]json.RawMessage
	if err := admin.Call(t.Context(), "/v1/features-catalog", map[string]string{"schema": contract.FeatureVersion}, &legacy); err != nil || len(legacy) != 1 {
		t.Fatalf("legacy discovery lost its node: %v, %v", legacy, err)
	}
	if len(legacy[0]["roots"]) == 0 || legacy[0]["workflow_profiles"] != nil || legacy[0]["workflow_delivery"] != nil {
		t.Fatalf("legacy discovery received a changed catalog shape: %v", legacy[0])
	}

	catalogs, err := admin.InstalledWorkflowCatalog(t.Context())
	if err != nil || len(catalogs) != 1 || !catalogs[0].WorkflowDelivery ||
		len(catalogs[0].WorkflowProfiles) != 1 || catalogs[0].WorkflowProfiles[0] != "release" {
		t.Fatalf("the opt-in catalog lost workflow discovery: %+v, %v", catalogs, err)
	}
}

func TestWorkflowOnlyTargetPublishesWithoutFeatureGrants(t *testing.T) {
	broker, admin, worker, config, root, _, _ := featureFixture(t)
	config.Features = false
	config.Delivery = &contract.DeliveryPermission{TimeoutSeconds: 60}
	instance := strings.Repeat("b", 64)
	target := workflowOnlyTarget(config, instance)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target, WorkflowOnly: true}
	ctx := context.Background()

	mixed := catalog
	mixed.DockerRead = true
	if err := worker.Call(ctx, "/v1/features-next", mixed, nil); err == nil {
		t.Fatal("workflow-only publication accepted Docker authority")
	}
	if err := worker.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	var legacy []contract.FeatureCatalog
	if err := admin.Call(ctx, "/v1/features-catalog", map[string]string{"schema": contract.FeatureVersion}, &legacy); err != nil || len(legacy) != 0 {
		t.Fatalf("legacy catalog exposed workflow-only peers: %v %v", legacy, err)
	}
	peers, err := admin.FeatureCatalog(ctx)
	if err != nil || len(peers) != 1 || peers[0].Target != target || !peers[0].WorkflowOnly {
		t.Fatalf("workflow-only peer was not discoverable: %v %v", peers, err)
	}
	if _, err := admin.SubmitFeature(ctx, fileFeatureRequest(t, catalog, "list")); err == nil {
		t.Fatal("workflow-only publication exposed a local file grant")
	}

	bundle := contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{{Path: "config.yml", Data: []byte("name: sent\nsteps: []\n")}}}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	request := contract.SubmitRequest{Submission: contract.Submission{ID: "workflow-only", Node: config.Node, BundleHash: digest, Target: target}, Bundle: &bundle}
	if err := validateWorkerDeliveryTarget(root, config, instance, request.Submission, ""); err != nil {
		t.Fatal(err)
	}
	if err := admin.Call(ctx, "/v1/submit", request, nil); err != nil {
		t.Fatal(err)
	}
	rooted := request
	rooted.ID = "workflow-only-root"
	rooted.Root = "project"
	if err := admin.Call(ctx, "/v1/submit", rooted, nil); err == nil {
		t.Fatal("workflow-only target accepted a root from a pre-existing feature grant")
	}
	if err := validateWorkerDeliveryTarget(root, config, instance, rooted.Submission, ""); err == nil {
		t.Fatal("workflow-only worker accepted a root from a pre-existing feature grant")
	}
	if err := validateWorkerDeliveryTarget(root, config, "new-instance", request.Submission, ""); err == nil {
		t.Fatal("restarted worker accepted a stale captured delivery")
	}

	broker.mutex.Lock()
	stale := broker.features.catalogs[config.Node]
	stale.ReceivedAt = time.Now().Add(-2 * contract.FeatureCatalogFreshness)
	broker.features.catalogs[config.Node] = stale
	broker.mutex.Unlock()
	peers, err = admin.FeatureCatalog(ctx)
	if err != nil || len(peers) != 0 {
		t.Fatalf("expired workflow-only peer remained visible: %v %v", peers, err)
	}
	var job *contract.Job
	if err := worker.Call(ctx, "/v1/next", map[string]string{"session": instance}, &job); err != nil || job != nil {
		t.Fatalf("stale workflow-only target acquired execution: %v %v", job, err)
	}
	if err := worker.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	if err := worker.Call(ctx, "/v1/next", map[string]string{"session": instance}, &job); err != nil || job == nil || job.ID != request.ID {
		t.Fatalf("catalog refresh failed to release the queued job: %+v, %v", job, err)
	}
}

func TestCapturedDeliveryTargetAdmissionAssignmentAndPulse(t *testing.T) {
	broker, admin, worker, config, _, _, catalog := featureFixture(t)
	bundle := contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{{Path: "config.yml", Data: []byte("name: sent\nsteps: []\n")}}}
	digest, _ := bundle.Digest()
	request := contract.SubmitRequest{Submission: contract.Submission{ID: "captured", Node: config.Node, BundleHash: digest, Target: catalog.Target, Root: "project"}, Bundle: &bundle}
	ctx := context.Background()
	for _, change := range []func(*contract.SubmitRequest){
		func(value *contract.SubmitRequest) { value.Target.Generation = strings.Repeat("b", 64) },
		func(value *contract.SubmitRequest) { value.Target.Fingerprint = strings.Repeat("b", 64) },
		func(value *contract.SubmitRequest) { value.Root = "missing" },
	} {
		changed := request
		change(&changed)
		if err := admin.Call(ctx, "/v1/submit", changed, nil); err == nil {
			t.Fatal("accepted changed captured target")
		}
	}
	if err := admin.Call(ctx, "/v1/submit", request, nil); err != nil {
		t.Fatal(err)
	}
	session := strings.Repeat("d", 64)
	var job contract.Job
	changed := catalog
	changed.Target.Generation = strings.Repeat("e", 64)
	if err := worker.Call(ctx, "/v1/features-next", changed, nil); err != nil {
		t.Fatal(err)
	}
	if err := worker.Call(ctx, "/v1/next", map[string]string{"session": session}, &job); err != nil || job.ID != "" {
		t.Fatal("assigned delivery after generation changed", err)
	}
	broker.mutex.Lock()
	status := broker.state.Jobs[request.ID].Status
	broker.mutex.Unlock()
	if status != "failure" {
		t.Fatal("stale target acquired execution ownership")
	}
	if err := worker.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	request.ID = "fresh-captured"
	if err := admin.Call(ctx, "/v1/submit", request, nil); err != nil {
		t.Fatal(err)
	}
	if err := worker.Call(ctx, "/v1/next", map[string]string{"session": session}, &job); err != nil {
		t.Fatal(err)
	}
	if job.Target != request.Target || job.Root != request.Root {
		t.Fatal("assignment lost captured target")
	}
	if err := worker.Call(ctx, "/v1/features-next", changed, nil); err != nil {
		t.Fatal(err)
	}
	var pulse map[string]bool
	message := map[string]string{"id": request.ID, "session": session}
	if err := worker.Call(ctx, "/v1/pulse", message, &pulse); err != nil || !pulse["cancel"] {
		t.Fatalf("stale target kept execution authority: %v %v", pulse, err)
	}
	if err := worker.Call(ctx, "/v1/bundle", message, nil); err == nil {
		t.Fatal("stale target downloaded source")
	}
}

func TestCapturedDeliveryWorkerRechecksLocalGenerationAndRoot(t *testing.T) {
	_, _, _, config, root, permissions, _ := featureFixture(t)
	instance := strings.Repeat("c", 64)
	target := contract.FeatureTarget{Node: config.Node, Fingerprint: remoteidentity.Fingerprint(config.MachineKey), Generation: Hash(instance + permissionFingerprint(permissions))}
	submission := contract.Submission{Node: config.Node, Target: target, Root: "project"}
	if err := validateWorkerDeliveryTarget(root, config, instance, submission, ""); err != nil {
		t.Fatal(err)
	}
	if err := validateWorkerDeliveryTarget(root, config, "another-instance", submission, ""); err == nil {
		t.Fatal("worker restart retained captured execution target")
	}
	permissions.Roots = nil
	if err := WritePrivate(filepath.Join(root, "features.json"), permissions); err != nil {
		t.Fatal(err)
	}
	if err := validateWorkerDeliveryTarget(root, config, instance, submission, ""); err == nil {
		t.Fatal("removed root retained captured execution target")
	}
	if err := validateWorkerDeliveryTarget(root, config, instance, contract.Submission{}, ""); err != nil {
		t.Fatal("legacy delivery compatibility changed", err)
	}
}

func TestLegacyOwnerWorkDoesNotRequireFeatureCatalog(t *testing.T) {
	broker, admin, worker, config, _, _, catalog := featureFixture(t)
	broker.mutex.Lock()
	broker.state.AccessPolicy = &contract.AccessPolicy{Name: "network"}
	pinned := contract.Submission{ID: "pending-pinned", Node: config.Node, Profile: "bench", Target: catalog.Target}
	broker.state.Jobs[pinned.ID] = contract.Job{Submission: pinned, Status: "queued", CreatedAt: time.Now().Add(-time.Minute)}
	delete(broker.features.catalogs, config.Node)
	broker.mutex.Unlock()

	request := contract.Submission{ID: "legacy", Node: config.Node, Profile: "bench"}
	if err := admin.Call(t.Context(), "/v1/submit", request, nil); err != nil {
		t.Fatal(err)
	}
	var job contract.Job
	if err := worker.Call(t.Context(), "/v1/next", map[string]string{"session": Hash("session")}, &job); err != nil || job.ID != request.ID {
		t.Fatalf("legacy owner work was not assigned: %+v, %v", job, err)
	}
	broker.mutex.Lock()
	status := broker.state.Jobs[pinned.ID].Status
	broker.mutex.Unlock()
	if status != "queued" {
		t.Fatalf("the earlier pinned job should wait for discovery, got %s", status)
	}
}

func TestScopedWorkflowWaitsForCatalogAndRechecksRetriedAssignment(t *testing.T) {
	broker, _, worker, config, _, _, catalog := featureFixture(t)
	catalog.WorkflowProfiles = []string{"bench"}
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	source := remoteidentityMustNew(t)
	client := remoteidentityMustNew(t)
	policy := &contract.AccessPolicy{Name: "network", Rules: []contract.AccessRule{{
		Source:      contract.ConnectionMember{Node: "source", Fingerprint: remoteidentity.Fingerprint(source.PublicKey)},
		Destination: contract.ConnectionMember{Node: config.Node, Fingerprint: catalog.Target.Fingerprint},
		ClientKey:   client.PublicKey, ClientTokenHash: Hash("client token"),
		Grants: []contract.AccessGrant{{Feature: "workflows.run", Profiles: []string{"bench"}}},
	}}}
	request := contract.Submission{ID: "scoped", Node: config.Node, Profile: "bench"}
	raw := marshal(t, request)
	broker.mutex.Lock()
	broker.state.Nodes["source"] = Enrollment{TokenHash: Hash("source token"), MachineKey: source.PublicKey}
	broker.state.AccessPolicy = policy
	_, err := broker.operatorFor("/v1/submit", raw, client.PublicKey)
	delete(broker.features.catalogs, config.Node)
	broker.mutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	session := map[string]string{"session": Hash("session")}
	var job contract.Job
	if err := worker.Call(t.Context(), "/v1/next", session, &job); err != nil || job.ID != "" {
		t.Fatalf("assigned job without current discovery: %+v, %v", job, err)
	}
	broker.mutex.Lock()
	status := broker.state.Jobs[request.ID].Status
	broker.mutex.Unlock()
	if status != "queued" {
		t.Fatalf("temporary catalog outage changed job status to %s", status)
	}

	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	if err := worker.Call(t.Context(), "/v1/next", session, &job); err != nil || job.ID != request.ID || job.CancelRequested {
		t.Fatalf("rediscovered worker did not receive active assignment: %+v, %v", job, err)
	}

	broker.mutex.Lock()
	broker.state.AccessPolicy = &contract.AccessPolicy{Name: policy.Name}
	broker.mutex.Unlock()
	if err := worker.Call(t.Context(), "/v1/next", session, &job); err != nil || job.ID != request.ID || !job.CancelRequested {
		t.Fatalf("retried revoked assignment still authorized execution: %+v, %v", job, err)
	}
	broker.mutex.Lock()
	broker.state.AccessPolicy = policy
	broker.mutex.Unlock()
	if err := worker.Call(t.Context(), "/v1/next", session, &job); err != nil || !job.CancelRequested {
		t.Fatalf("regrant revived the cancelled assignment: %+v, %v", job, err)
	}
}

func TestCapturedCLIProfileRequiresExactReviewedArguments(t *testing.T) {
	_, owner, worker, config, root, permissions, _ := featureFixture(t)
	const instance = "exact-test-instance"
	const profileName = "reviewed-cli"
	arguments := []string{"--version"}
	config.Profiles = map[string]contract.Profile{profileName: {CLIArguments: arguments}}
	target := contract.FeatureTarget{
		Node: config.Node, Fingerprint: remoteidentity.Fingerprint(config.MachineKey),
		Generation: Hash(instance + permissionFingerprint(permissions)),
	}

	submission := contract.Submission{Node: config.Node, Target: target, Profile: profileName}
	if err := validateWorkerDeliveryTarget(root, config, instance, submission, ""); err == nil || !strings.Contains(err.Error(), "reviewed arguments") {
		t.Fatalf("CLI profile without reviewed arguments was accepted: %v", err)
	}

	classic := submission
	classic.Target = contract.FeatureTarget{}
	classic.ID = "classic-cli-profile"
	if err := owner.Call(t.Context(), "/v1/submit", classic, nil); err != nil {
		t.Fatalf("classic owner submission failed: %v", err)
	}
	var assigned *contract.Job
	if err := worker.Call(t.Context(), "/v1/next", map[string]string{"session": Hash("classic CLI assignment")}, &assigned); err != nil || assigned == nil {
		t.Fatalf("worker did not receive the classic job: %v", err)
	}
	if assigned.Submission != classic || assigned.RequestedBy != "" {
		t.Fatalf("broker changed the classic owner submission: %+v", assigned)
	}
	if err := validateWorkerDeliveryTarget(root, config, instance, assigned.Submission, assigned.RequestedBy); err != nil {
		t.Fatalf("classic owner could not run a configured CLI profile: %v", err)
	}
	if err := validateWorkerDeliveryTarget(root, config, instance, classic, "delegated-caller"); err == nil {
		t.Fatal("delegated caller submitted a CLI profile without a captured target or reviewed arguments")
	}

	submission.ProfileArgvSHA256 = contract.InstalledCLIArgumentsDigest(arguments)
	if err := validateWorkerDeliveryTarget(root, config, instance, submission, "delegated-caller"); err != nil {
		t.Fatalf("CLI profile with exact reviewed arguments failed: %v", err)
	}
}
