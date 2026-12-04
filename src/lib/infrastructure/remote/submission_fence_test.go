package remote

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func TestSubmissionFenceSurvivesArchiveAndRejectsLateAdmission(t *testing.T) {
	broker := archiveTestBroker(t)
	broker.state.Jobs = map[string]contract.Job{}
	bundle := contract.Bundle{
		WorkflowFile: "config.yml",
		Files:        []contract.BundleFile{{Path: "config.yml", Data: []byte("name: fixture\nsteps: []\n")}},
	}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	submission := contract.Submission{ID: "fenced-job", Node: "node", BundleHash: digest}
	for range 2 {
		value, err := archiveOperator(broker, contract.SubmissionFencePath, submission)
		if err != nil || value != (contract.SubmissionFenceResult{Fenced: true}) {
			t.Fatalf("could not durably fence the exact submission: %+v, %v", value, err)
		}
	}
	fence := broker.state.Jobs[submission.ID]
	if !fence.SubmissionFenced || !fence.Resolved() || fence.Session != "" || fence.Result != nil {
		t.Fatalf("unexpected fence metadata: %+v", fence)
	}

	for index := range contract.MaxJobs - 1 {
		id := fmt.Sprintf("queued-%03d", index)
		broker.state.Jobs[id] = contract.Job{
			Submission: contract.Submission{ID: id, Node: "node", Profile: "bench"},
			Status:     "queued", CreatedAt: time.Now(),
		}
	}
	if _, err := archiveSubmit(broker, "another-job"); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBroker(filepath.Dir(broker.path))
	if err != nil {
		t.Fatal(err)
	}
	archived, fromArchive, err := restarted.lookupJob(submission.ID)
	if err != nil || !fromArchive || !archived.SubmissionFenced || archived.Submission != submission {
		t.Fatalf("the archived fence was not preserved on restart: %+v, archive=%t, %v", archived, fromArchive, err)
	}
	value, err := archiveOperator(restarted, contract.SubmissionFencePath, submission)
	if err != nil || value != (contract.SubmissionFenceResult{Fenced: true}) {
		t.Fatalf("rechecking the archived fence failed: %+v, %v", value, err)
	}
	if _, err := archiveOperator(restarted, "/v1/submit", contract.SubmitRequest{Submission: submission, Bundle: &bundle}); !IsAccessDenied(err) {
		t.Fatalf("late fenced submission was not rejected: %v", err)
	}
	path, err := restarted.bundlePath(submission.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(restarted.state.Jobs) != contract.MaxJobs {
		t.Fatalf("late fenced submission touched the bundle or hot queue: %v", err)
	}
}

func TestSubmissionFencePreservesExistingAdmissionAndChecksOwner(t *testing.T) {
	broker := archiveTestBroker(t)
	value, err := archiveSubmit(broker, "admitted-job")
	if err != nil {
		t.Fatal(err)
	}
	job := value.(contract.Job)
	result, err := archiveOperator(broker, contract.SubmissionFencePath, job.Submission)
	if err != nil || result != (contract.SubmissionFenceResult{}) {
		t.Fatalf("existing admission was not reported: %+v, %v", result, err)
	}
	if current := broker.state.Jobs[job.ID]; current.SubmissionFenced || current.Status != "queued" {
		t.Fatalf("fencing an admitted ID changed the job: %+v", current)
	}

	mismatch := job.Submission
	mismatch.Profile = "different"
	if _, err := archiveOperator(broker, contract.SubmissionFencePath, mismatch); !IsAccessDenied(err) {
		t.Fatalf("a different submission matched the admitted ID: %v", err)
	}
	if _, err := broker.operatorFor(contract.SubmissionFencePath, marshal(t, job.Submission), "another-client"); !IsAccessDenied(err) {
		t.Fatalf("another owner matched the admitted ID: %v", err)
	}

	fenced := contract.Submission{ID: "unadmitted", Node: "node", Profile: "bench"}
	if _, err := archiveOperator(broker, contract.SubmissionFencePath, fenced); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.operatorFor(contract.SubmissionFencePath, marshal(t, fenced), "another-client"); !IsAccessDenied(err) {
		t.Fatalf("another owner matched the reserved ID: %v", err)
	}
}

func TestSubmissionFenceDoesNotConfirmFailedPublication(t *testing.T) {
	broker := archiveTestBroker(t)
	broker.state.Jobs = map[string]contract.Job{}
	if err := broker.save(); err != nil {
		t.Fatal(err)
	}

	original := broker.path + ".parked"
	if err := os.Rename(broker.path, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(broker.path, 0o700); err != nil {
		t.Fatal(err)
	}
	submission := contract.Submission{ID: "failed-publication", Node: "node", Profile: "bench"}
	value, err := archiveOperator(broker, contract.SubmissionFencePath, submission)
	if err == nil || value != (contract.SubmissionFenceResult{}) || !broker.poisoned {
		t.Fatalf("publication failure produced fence proof: %+v, %v", value, err)
	}
	if _, exists := broker.state.Jobs[submission.ID]; exists {
		t.Fatal("broker retained an unpublished fence in memory")
	}
	if err := os.Remove(broker.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(original, broker.path); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBroker(filepath.Dir(broker.path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := archiveOperator(restarted, "/v1/submit", submission); err != nil {
		t.Fatalf("an unconfirmed fence unexpectedly blocked admission after restart: %v", err)
	}
}

func TestSubmissionFenceDoesNotEvictUnresolvedWork(t *testing.T) {
	broker := archiveTestBroker(t)
	for id, job := range broker.state.Jobs {
		job.Status = "queued"
		broker.state.Jobs[id] = job
	}
	submission := contract.Submission{ID: "no-fence-room", Node: "node", Profile: "bench"}
	value, err := archiveOperator(broker, contract.SubmissionFencePath, submission)
	if err == nil || value != (contract.SubmissionFenceResult{}) ||
		len(broker.state.Jobs) != contract.MaxJobs || broker.poisoned {
		t.Fatalf("capacity refusal changed or poisoned the job window: %+v, %v", value, err)
	}
}

func TestSubmissionFenceSerializesWithAdmissionOnSignedScopedConnection(t *testing.T) {
	broker, client, worker, catalog, _, rule := scopedFeatureCancellationFixture(t)
	catalog.WorkflowProfiles = []string{"bench"}
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	submission := contract.Submission{ID: "race-job", Node: catalog.Target.Node, Target: catalog.Target, Profile: "bench"}
	if err := client.Call(t.Context(), contract.SubmissionFencePath, submission, nil); !IsAccessDenied(err) {
		t.Fatalf("a signed caller without the workflow grant could fence: %v", err)
	}
	rule.Grants = append(rule.Grants, contract.AccessGrant{Feature: "workflows.run", Profiles: []string{"bench"}})
	broker.mutex.Lock()
	broker.state.AccessPolicy.Rules[0] = rule
	broker.mutex.Unlock()

	var proof contract.SubmissionFenceResult
	fenceDone := make(chan error, 1)
	submitDone := make(chan error, 1)
	start := make(chan struct{})
	go func() {
		<-start
		fenceDone <- client.Call(t.Context(), contract.SubmissionFencePath, submission, &proof)
	}()
	go func() {
		<-start
		submitDone <- client.Call(t.Context(), "/v1/submit", submission, nil)
	}()
	close(start)
	fenceErr, submitErr := <-fenceDone, <-submitDone
	if fenceErr != nil || (proof.Fenced && !IsAccessDenied(submitErr)) || (!proof.Fenced && submitErr != nil) {
		t.Fatalf("admission and fence disagreed: fence=%+v, fence error=%v, submit error=%v", proof, fenceErr, submitErr)
	}

	var workerJob contract.Job
	session := map[string]string{"session": Hash("fence race worker session")}
	err := worker.Call(t.Context(), "/v1/next", session, &workerJob)
	if err != nil || (proof.Fenced && workerJob.ID != "") || (!proof.Fenced && workerJob.Submission != submission) {
		t.Fatalf("worker assignment disagreed with the fence: %+v, fence=%+v, %v", workerJob, proof, err)
	}
}

func TestSubmissionFenceRequiresOperatorExecuteProof(t *testing.T) {
	_, admin, _, _, _, _, _ := featureFixture(t)
	unsigned, err := NewClient(admin.Endpoint, admin.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer unsigned.HTTP.CloseIdleConnections()
	submission := contract.Submission{ID: "operator-proof", Node: "node", Profile: "bench"}
	if err := unsigned.Call(t.Context(), contract.SubmissionFencePath, submission, nil); err == nil {
		t.Fatal("operator bearer fenced a job without a signed execute proof")
	}
	var proof contract.SubmissionFenceResult
	if err := admin.Call(t.Context(), contract.SubmissionFencePath, submission, &proof); err != nil || !proof.Fenced {
		t.Fatalf("signed operator could not fence the submission: %+v, %v", proof, err)
	}
}

func TestSubmissionFenceRejectsWorkerExecutionMetadata(t *testing.T) {
	valid := contract.Job{
		Submission: contract.Submission{ID: "fenced", Node: "node", Profile: "bench"},
		Status:     "cancelled", SubmissionFenced: true,
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	valid.Session = Hash("unexpected worker session")
	if err := valid.Validate(); err == nil {
		t.Fatal("a non-admission fence validated with a worker assignment")
	}
	if _, changed := valid.Cancel(); changed {
		t.Fatal("cancel changed an existing submission fence")
	}
}
