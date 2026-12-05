package remote

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestExactJobCancellationIsIdempotent(t *testing.T) {
	broker := archiveTestBroker(t)
	job := broker.state.Jobs["job-000"]
	job.Status = "running"
	broker.state.Jobs[job.ID] = job

	mismatched := job.Submission
	mismatched.Profile = "another-profile"
	request := contract.JobCancelRequest{ID: job.ID, Submission: &mismatched}
	if _, err := archiveOperator(broker, "/v1/cancel", request); !errors.Is(err, errAccessDenied) {
		t.Fatalf("mismatched submission was not denied: %v", err)
	}
	if broker.state.Jobs[job.ID].CancelRequested {
		t.Fatal("mismatched submission cancelled the worker job")
	}

	request.Submission = &job.Submission
	if _, err := archiveOperator(broker, "/v1/cancel", request); err != nil {
		t.Fatal(err)
	}
	var saved BrokerState
	if err := ReadPrivate(broker.path, &saved); err != nil {
		t.Fatal(err)
	}
	admitted := saved.Jobs[job.ID]
	if !admitted.CancelRequested || admitted.Status != job.Status || admitted.Session != job.Session {
		t.Fatalf("cancel changed the original assignment: %+v", admitted)
	}

	// A retry must succeed even without a writable state file because the
	// matching cancellation and its worker-visible flag were already saved.
	if err := os.Remove(broker.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(broker.path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, request := range []contract.JobCancelRequest{request, {ID: job.ID}} {
		retried, err := archiveOperator(broker, "/v1/cancel", request)
		if err != nil || !retried.(contract.Job).CancelRequested || broker.state.Jobs[job.ID].Session != admitted.Session {
			t.Fatalf("cancel retry changed or rewrote the worker assignment: %+v, %v", retried, err)
		}
	}
}

func TestExactJobCancellationKeepsLegacyRequestDecodingStrict(t *testing.T) {
	submission := contract.Submission{ID: "job", Node: "node", Profile: "bench"}
	exact := marshal(t, contract.JobCancelRequest{ID: submission.ID, Submission: &submission})
	var legacy struct {
		ID string `json:"id"`
	}
	if err := Decode(exact, &legacy); err == nil {
		t.Fatal("legacy decoder accepted an unsupported exact cancellation")
	}
	if err := Decode(marshal(t, contract.JobCancelRequest{ID: submission.ID}), &legacy); err != nil || legacy.ID != submission.ID {
		t.Fatalf("legacy cancellation no longer decodes: %+v, %v", legacy, err)
	}
	if _, err := decodeJobOperatorRequest("/v1/job", exact); err == nil {
		t.Fatal("job lookup accepted cancellation-only fields")
	}
}

func TestExactJobCancellationOnSignedScopedConnection(t *testing.T) {
	broker, client, worker, catalog, _, rule := scopedFeatureCancellationFixture(t)
	catalog.WorkflowProfiles = []string{"bench"}
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	rule.Grants = append(rule.Grants, contract.AccessGrant{Feature: "workflows.run", Profiles: []string{"bench"}})
	broker.mutex.Lock()
	broker.state.AccessPolicy.Rules[0] = rule
	broker.mutex.Unlock()

	submission := contract.Submission{ID: "paired-cancel", Node: catalog.Target.Node, Target: catalog.Target, Profile: "bench"}
	if err := client.Call(t.Context(), "/v1/submit", submission, nil); err != nil {
		t.Fatal(err)
	}

	session := Hash("worker cancellation fixture")
	var job contract.Job
	if err := worker.Call(t.Context(), "/v1/next", map[string]string{"session": session}, &job); err != nil || job.ID != submission.ID {
		t.Fatalf("worker did not receive the exact job: %+v, %v", job, err)
	}
	pulse := func(wantCancel bool) {
		t.Helper()
		var status map[string]bool
		request := map[string]string{"id": job.ID, "session": session}
		if err := worker.Call(t.Context(), "/v1/pulse", request, &status); err != nil || status["cancel"] != wantCancel {
			t.Fatalf("worker cancellation = %t, want %t: %v", status["cancel"], wantCancel, err)
		}
	}

	mismatched := submission
	mismatched.Profile = "another"
	if err := client.Call(t.Context(), "/v1/cancel", contract.JobCancelRequest{ID: job.ID, Submission: &mismatched}, nil); !IsAccessDenied(err) {
		t.Fatalf("signed cancellation of a different submission was not denied: %v", err)
	}
	pulse(false)

	exact := contract.JobCancelRequest{ID: job.ID, Submission: &submission}
	for range 2 {
		var cancelled contract.Job
		if err := client.Call(t.Context(), "/v1/cancel", exact, &cancelled); err != nil || cancelled.Submission != submission || !cancelled.CancelRequested {
			t.Fatalf("signed exact cancellation did not retain the admitted job: %+v, %v", cancelled, err)
		}
		pulse(true)
	}
}

func TestExactJobCancellationDoesNotKeepAnUnpublishedFlag(t *testing.T) {
	broker := archiveTestBroker(t)
	job := broker.state.Jobs["job-000"]
	job.Status = "queued"
	job.Session = ""
	broker.state.Jobs[job.ID] = job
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
	request := contract.JobCancelRequest{ID: job.ID, Submission: &job.Submission}
	result, err := archiveOperator(broker, "/v1/cancel", request)
	if err == nil || result != nil || !broker.poisoned {
		t.Fatalf("failed publication was acknowledged: %+v, %v", result, err)
	}
	if current := broker.state.Jobs[job.ID]; current.CancelRequested || current.Status != "queued" {
		t.Fatalf("broker retained an unpublished cancellation: %+v", current)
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
	if _, err := archiveOperator(restarted, "/v1/cancel", request); err != nil {
		t.Fatal(err)
	}
	var saved BrokerState
	if err := ReadPrivate(restarted.path, &saved); err != nil {
		t.Fatal(err)
	}
	if cancelled := saved.Jobs[job.ID]; !cancelled.CancelRequested || cancelled.Status != "cancelled" {
		t.Fatalf("the healthy broker did not durably record the exact retry: %+v", cancelled)
	}
}
