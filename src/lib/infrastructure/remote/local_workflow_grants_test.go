package remote

import (
	"encoding/json"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func TestStoppedLocalWorkerAllowsOnlyRetainedSubmissions(t *testing.T) {
	broker, worker, caller, err := provisionLocalWorkflowBroker(privateTestDirectory(t), LocalWorkerFeatures{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	target := contract.FeatureTarget{
		Node:        worker.Node,
		Fingerprint: broker.state.AccessPolicy.Rules[0].Destination.Fingerprint,
		Generation:  Hash("generation"),
	}
	broker.localWorkflowGrants = &localWorkflowGrants{
		workerDone: done, client: caller.MachineKey, target: target,
		pending: map[string]localWorkflowGrant{},
	}
	monitor := LocalWorkflowMonitor{broker: broker, Target: target, workerDone: done}
	bundle := contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{{Path: "config.yml", Data: []byte("steps: []")}}}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	submission := contract.Submission{ID: "admitted", Node: target.Node, Target: target, BundleHash: digest}
	pending := submission
	pending.ID = "pending"
	if err := monitor.AuthorizeSubmission(pending); err != nil {
		t.Fatal(err)
	}
	broker.state.Jobs[submission.ID] = contract.Job{
		Submission: submission, RequestedBy: caller.MachineKey,
		RequestedWorkerFingerprint: target.Fingerprint, CreatedAt: time.Now(), Status: "queued",
	}
	close(done)

	if err := monitor.AuthorizeSubmission(submission); err != nil {
		t.Fatalf("retained submission could not be recovered: %v", err)
	}
	if err := monitor.AuthorizeSubmission(pending); err == nil || broker.localWorkflowAllows(caller.MachineKey, pending, target.Fingerprint) {
		t.Fatal("pending submission remained authorized after worker exit")
	}
	different := submission
	different.BundleHash = Hash("different")
	if err := monitor.AuthorizeSubmission(different); err == nil || broker.localWorkflowAllows(caller.MachineKey, different, target.Fingerprint) {
		t.Fatal("accepted different work under the retained ID")
	}

	request, err := json.Marshal(contract.SubmitRequest{Submission: submission, Bundle: &bundle})
	if err != nil {
		t.Fatal(err)
	}
	admission := operatorAdmission{scopedClient: caller.MachineKey}
	replayed, err := broker.scopedOperator(t.Context(), admission, "/v1/submit", request)
	if err != nil || replayed.(contract.Job).Submission != submission {
		t.Fatalf("scoped retry did not recover the admitted job: %v", err)
	}
	jobRequest := []byte(`{"id":"admitted"}`)
	result, err := broker.scopedOperator(t.Context(), admission, "/v1/job", jobRequest)
	if err != nil || result.(contract.Job).Submission != submission {
		t.Fatalf("scoped readback of admitted job failed: %v", err)
	}

	admission.scopedClient = "other-client"
	if _, err := broker.scopedOperator(t.Context(), admission, "/v1/job", jobRequest); err == nil {
		t.Fatal("another caller read the retained job")
	}
}
