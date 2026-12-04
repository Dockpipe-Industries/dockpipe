package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type workflowCancellationTransport func(*http.Request) (*http.Response, error)

func (transport workflowCancellationTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestMonitoredWorkflowCancellationUsesTheExactSubmission(t *testing.T) {
	submission := contract.Submission{ID: "cancel-fixture", Node: "worker"}
	running := contract.Job{Submission: submission, Status: "running"}
	cancelled := contract.Job{Submission: submission, Status: "cancelled", CancelRequested: true}
	completed := contract.Job{Submission: submission, Status: "success"}
	completedResult := completed
	completedResult.Result = &contract.Result{Status: "success"}
	mismatch := cancelled
	mismatch.Submission.Root = "another-root"

	type brokerReply struct {
		route string
		job   contract.Job
		err   error
	}
	for _, scenario := range []struct {
		name          string
		replies       []brokerReply
		beforeFailure int
		status        string
	}{
		{
			name: "lookup failure before cancellation",
			replies: []brokerReply{
				{route: "/v1/job", err: io.ErrUnexpectedEOF},
				{route: "/v1/job", job: running},
				{route: "/v1/cancel", job: cancelled},
			},
			status: "cancelled",
		},
		{
			name:          "cancel failed before dispatch",
			beforeFailure: 2,
			replies: []brokerReply{
				{route: "/v1/job", job: running},
				{route: "/v1/job", job: running},
				{route: "/v1/cancel", job: cancelled},
			},
			status: "cancelled",
		},
		{
			name: "lost cancellation reply",
			replies: []brokerReply{
				{route: "/v1/job", job: running},
				{route: "/v1/cancel", err: io.ErrUnexpectedEOF},
				{route: "/v1/job", err: io.ErrUnexpectedEOF},
				{route: "/v1/job", job: running},
				{route: "/v1/job", job: cancelled},
			},
			status: "cancelled",
		},
		{
			name: "completion before dispatch",
			replies: []brokerReply{
				{route: "/v1/job", job: completed},
				{route: "/v1/job", job: completedResult},
			},
			status: "succeeded",
		},
		{
			name: "lookup identifies a different submission",
			replies: []brokerReply{
				{route: "/v1/job", job: mismatch},
			},
		},
		{
			name: "reconciliation identifies a different submission",
			replies: []brokerReply{
				{route: "/v1/job", job: running},
				{route: "/v1/cancel", err: io.ErrUnexpectedEOF},
				{route: "/v1/job", job: mismatch},
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			replies := scenario.replies
			transport := workflowCancellationTransport(func(request *http.Request) (*http.Response, error) {
				if len(replies) == 0 || request.URL.Path != replies[0].route {
					t.Fatalf("unexpected broker route %s", request.URL.Path)
				}
				var reference remoteJobRef
				err := json.NewDecoder(request.Body).Decode(&reference)
				_ = request.Body.Close()
				if err != nil || reference.ID != submission.ID {
					t.Fatalf("unexpected job reference %+v: %v", reference, err)
				}

				reply := replies[0]
				replies = replies[1:]
				if reply.err != nil {
					return nil, reply.err
				}
				payload, err := json.Marshal(reply.job)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
			})
			client := &remote.Client{Endpoint: "https://broker.example.invalid", HTTP: &http.Client{Transport: transport}}
			calls := 0
			client.CheckScopedSession = func() error {
				calls++
				if calls == scenario.beforeFailure {
					return errors.New("temporary connection setup failure")
				}
				return nil
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()

			run, confirmed := cancelMonitoredWorkflow(ctx, client, submission, false)
			if len(replies) != 0 || confirmed != (scenario.status != "") || run.Status != scenario.status ||
				run.CancelRequested != (scenario.status == "cancelled") {
				t.Fatalf("unexpected cancellation result %+v, confirmed=%t, remaining replies=%d", run, confirmed, len(replies))
			}
		})
	}
}

func TestMonitoredWorkflowSubmissionFailsWhenNeverDispatched(t *testing.T) {
	client := &remote.Client{
		Endpoint: "https://broker.example.invalid",
		CheckScopedSession: func() error {
			return remote.ErrOperatorLocked
		},
		HTTP: &http.Client{Transport: workflowCancellationTransport(func(request *http.Request) (*http.Response, error) {
			t.Fatalf("undispatched submission attempted HTTP %s", request.URL.Path)
			return nil, nil
		})},
	}

	submission := contract.Submission{ID: "submission-fixture", Node: "worker"}
	result := runMonitoredBundle(t.Context(), client, contract.SubmitRequest{Submission: submission})
	if result.Status != "failed" || result.FailureReason != "could not send the workflow submission to the broker" {
		t.Fatalf("submission that never reached HTTP remained unconfirmed: %+v", result)
	}
}

func TestMonitoredWorkflowRecoveryCancelsTheExactReservedSubmission(t *testing.T) {
	const id = "recovered-cancel"
	submission := contract.Submission{ID: id, Node: "worker", Profile: "reviewed"}
	transport := workflowCancellationTransport(func(request *http.Request) (*http.Response, error) {
		var cancelRequest contract.JobCancelRequest
		err := json.NewDecoder(request.Body).Decode(&cancelRequest)
		_ = request.Body.Close()
		if err != nil || cancelRequest.ID != id {
			t.Fatalf("unexpected cancellation target: %+v, %v", cancelRequest, err)
		}

		job := contract.Job{Submission: submission, Status: "running"}
		if request.URL.Path == "/v1/cancel" {
			if cancelRequest.Submission == nil || *cancelRequest.Submission != submission {
				t.Fatalf("recovery sent a cancellation without the exact submission: %+v", cancelRequest)
			}
			job.Status, job.CancelRequested = "cancelled", true
		}
		payload, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
	})
	client := &remote.Client{Endpoint: "https://broker.example.invalid", HTTP: &http.Client{Transport: transport}}

	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	service := workflowapi.NewService(ctx, "", func(string) error { return nil }, func(ctx context.Context, _ api.Revision, _ string) api.Run {
		<-ctx.Done()
		if !workflowapi.MarkBrokerCancellation(ctx, true) {
			t.Error("could not simulate the persisted reservation before dispatch")
		}
		return api.Run{Status: "unknown"}
	}, func() (string, error) { return id, nil })
	service.ReconcileBrokerRuns(func(api.Revision) bool { return true }, func(ctx context.Context, _ api.Revision, _ string, pending bool) (api.Run, bool) {
		if !pending {
			t.Error("recovery did not receive the accepted cancellation")
		}
		return cancelMonitoredWorkflow(ctx, client, submission, true)
	})
	review := service.Validate(api.ValidateRequest{YAML: "broker workflow"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	run, failure := service.Start(api.StartRequest{
		Target: "local", RevisionID: review.RevisionID, ApprovalID: approval.ID, IdempotencyKey: id,
	})
	if failure != nil {
		t.Fatal(failure)
	}
	if _, failure := service.Cancel(run.ID); failure != nil {
		t.Fatal(failure)
	}

	service.Wait()
	result, failure := service.Get(id)
	if failure != nil || result.Status != "cancelled" || !result.CancelRequested {
		t.Fatalf("recovery did not cancel the original job: %+v, %v", result, failure)
	}
}

func TestMonitoredWorkflowRecoveryRequiresDurableFenceForMissingSubmission(t *testing.T) {
	submission := contract.Submission{ID: "fence-fixture", Node: "worker", Profile: "fixture"}
	for _, test := range []struct {
		name            string
		job             *contract.Job
		fenceStatus     int
		fenced          bool
		legacyRun       bool
		cancelRequested bool
		runStatus       string
	}{
		{name: "missing job fenced", fenceStatus: http.StatusOK, fenced: true, runStatus: "failed"},
		{name: "cancelled before admission", fenceStatus: http.StatusOK, fenced: true, cancelRequested: true, runStatus: "cancelled"},
		{name: "broker already admitted the job", fenceStatus: http.StatusOK},
		{name: "older broker", fenceStatus: http.StatusNotFound},
		{name: "legacy run without recorded submission authority", legacyRun: true},
		{name: "failed to persist fence", fenceStatus: http.StatusConflict},
		{name: "known job uses its result", job: &contract.Job{
			Submission: submission, Status: "success", Result: &contract.Result{Status: "success"},
		}, runStatus: "succeeded"},
		{name: "conflicting job is not fenced", job: &contract.Job{
			Submission: contract.Submission{ID: submission.ID, Node: "different-worker"}, Status: "running",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fenceCalls := 0
			transport := workflowCancellationTransport(func(request *http.Request) (*http.Response, error) {
				defer request.Body.Close()

				status := http.StatusOK
				var body any
				switch request.URL.Path {
				case "/v1/job":
					body = test.job
					if test.job == nil {
						status = http.StatusConflict
					}
				case contract.SubmissionFencePath:
					fenceCalls++
					var candidate contract.Submission
					if err := json.NewDecoder(request.Body).Decode(&candidate); err != nil || candidate != submission {
						t.Fatalf("unexpected fenced submission %+v: %v", candidate, err)
					}
					status = test.fenceStatus
					body = contract.SubmissionFenceResult{Fenced: test.fenced}
				default:
					t.Fatalf("unexpected broker route %s", request.URL.Path)
				}

				encoded, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(encoded))}, nil
			})
			client := &remote.Client{Endpoint: "https://broker.example.invalid", HTTP: &http.Client{Transport: transport}}
			run, confirmed := reconcileMonitoredSubmission(t.Context(), client, submission, test.cancelRequested, !test.legacyRun)
			if confirmed != (test.runStatus != "") || run.Status != test.runStatus {
				t.Fatalf("unexpected recovery result %+v, confirmed=%t", run, confirmed)
			}

			wantCalls := 0
			if test.job == nil && !test.legacyRun {
				wantCalls = 1
			}
			if fenceCalls != wantCalls {
				t.Fatalf("expected %d broker fence calls, got %d", wantCalls, fenceCalls)
			}
		})
	}
}
