package remote

import (
	"context"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestCapturedAppWorkflowWorker(t *testing.T) {
	_, owner, worker, config, root, _, _ := featureFixture(t)
	config.Features = false
	config.Profiles = map[string]contract.Profile{
		"classic": {Workdir: root, Workflow: "classic", TimeoutSeconds: 60},
		"web-app": {
			Workdir: root, Workflow: "web-app", TimeoutSeconds: 60,
			App: &contract.AppPresentation{Title: "Web app", Kind: contract.AppKindWeb, URL: "https://app.example.test/home"},
		},
	}
	if err := ValidateWorkerAuthority(config); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	instance := Hash("original worker")
	target := workflowOnlyTarget(config, instance)
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target, WorkflowOnly: true}
	advertiseWorkflowGrants(&catalog, config)
	unbound := catalog
	unbound.WorkflowProfiles = []string{"classic"}
	if err := worker.Call(ctx, "/v1/features-next", unbound, nil); err == nil {
		t.Fatal("publication accepted an app with no advertised worker profile")
	}
	if err := worker.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	var legacy []contract.FeatureCatalog
	if err := owner.Call(ctx, "/v1/features-catalog",
		map[string]any{"schema": contract.FeatureVersion, "include_workflow_only": true}, &legacy); err != nil ||
		len(legacy) != 1 || len(legacy[0].Apps) != 0 {
		t.Fatalf("legacy discovery received new app fields: %+v, %v", legacy, err)
	}
	peers, err := owner.FeatureCatalog(ctx)
	if err != nil || len(peers) != 1 || len(peers[0].Apps) != 1 ||
		peers[0].Target != target || peers[0].Apps[0].Profile != "web-app" {
		t.Fatalf("app from a workflow-only worker was not discoverable: %+v, %v", peers, err)
	}

	request := contract.SubmitRequest{Submission: contract.Submission{
		ID: "captured-app", Node: config.Node, Target: target, Profile: "web-app",
	}}
	if err := validateWorkerDeliveryTarget(root, config, instance, request.Submission, ""); err != nil {
		t.Fatal(err)
	}
	classic := request
	classic.ID, classic.Profile = "captured-classic", "classic"
	unavailable := classic
	unavailable.Profile = "unavailable"
	if err := owner.Call(ctx, "/v1/submit", unavailable, nil); err == nil {
		t.Fatal("broker accepted an unavailable workflow profile")
	}
	if err := validateWorkerDeliveryTarget(root, config, instance, unavailable.Submission, ""); err == nil {
		t.Fatal("worker accepted an unavailable workflow profile")
	}
	if err := validateWorkerDeliveryTarget(root, config, instance, classic.Submission, ""); err != nil {
		t.Fatalf("worker refused its captured workflow profile: %v", err)
	}
	if err := owner.Call(ctx, "/v1/submit", classic, nil); err != nil {
		t.Fatalf("installed workflow did not queue: %v", err)
	}
	var cancelled contract.Job
	if err := owner.Call(ctx, "/v1/cancel", map[string]string{"id": classic.ID}, &cancelled); err != nil ||
		cancelled.ID != classic.ID || cancelled.Status != "cancelled" {
		t.Fatalf("installed workflow cancellation: %+v, %v", cancelled, err)
	}

	if err := owner.Call(ctx, "/v1/submit", request, nil); err != nil {
		t.Fatal(err)
	}

	restarted := Hash("restarted worker")
	catalog.Target = workflowOnlyTarget(config, restarted)
	if err := worker.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	if err := validateWorkerDeliveryTarget(root, config, restarted, request.Submission, ""); err == nil {
		t.Fatal("replacement worker accepted a captured generation")
	}
	stale := request
	stale.ID = "stale-app"
	if err := owner.Call(ctx, "/v1/submit", stale, nil); err == nil {
		t.Fatal("broker accepted a new request with a stale target")
	}

	var assignment *contract.Job
	if err := worker.Call(ctx, "/v1/next", map[string]string{"session": Hash("replacement session")}, &assignment); err != nil || assignment != nil {
		t.Fatalf("replacement worker received the queued app: %+v, %v", assignment, err)
	}
	var job contract.Job
	if err := owner.Call(ctx, "/v1/job", map[string]string{"id": request.ID}, &job); err != nil ||
		job.Status != "failure" || job.Result == nil || !strings.Contains(job.Result.Log, "generation changed") {
		t.Fatalf("queued app did not record a stale-target refusal: %+v, %v", job, err)
	}
}
