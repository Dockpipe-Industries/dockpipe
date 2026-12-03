package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPMonitoredWorkflowReadsJobAfterLostSubmissionReply(t *testing.T) {
	const source = "name: monitor\nsteps:\n  - kind: host\n    cmd: printf 'monitor-marker\\n'\n"
	const runID = "local-monitor-fixture"
	target := contract.FeatureTarget{Node: "fixture-worker", Fingerprint: strings.Repeat("a", 64), Generation: strings.Repeat("b", 64)}
	bundle := contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{{Path: "config.yml", Data: []byte(source)}}}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	expected := contract.Submission{ID: runID, Node: target.Node, Target: target, Root: "project", BundleHash: digest}
	var submissions, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/submit":
			submissions.Add(1)
			var received contract.SubmitRequest
			if err := json.NewDecoder(request.Body).Decode(&received); err != nil || received.Submission != expected || received.Bundle == nil {
				t.Errorf("received submission %+v: %v", received, err)
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			gotDigest, err := received.Bundle.Digest()
			if err != nil || gotDigest != digest {
				t.Errorf("workflow bundle did not match review: %s, %v", gotDigest, err)
			}
			writer.WriteHeader(http.StatusServiceUnavailable)
		case "/v1/job":
			var ref mcpRemoteJobRef
			if err := json.NewDecoder(request.Body).Decode(&ref); err != nil || ref.ID != runID {
				t.Errorf("looked up a different job: %+v, %v", ref, err)
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			job := contract.Job{Submission: expected, Status: "queued", RequestedBy: "fixture-caller"}
			if reads.Add(1) > 1 {
				job.Status = "success"
				job.Result = &contract.Result{Status: "success", Log: "monitor-marker\n"}
			}
			if err := json.NewEncoder(writer).Encode(job); err != nil {
				t.Error(err)
			}
		default:
			t.Errorf("unexpected broker operation %s", request.URL.Path)
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, err := remote.NewClient(server.URL, strings.Repeat("c", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	worker := api.WorkflowWorker{Node: target.Node, Fingerprint: target.Fingerprint, Generation: target.Generation, Root: expected.Root}
	service := workflowapi.NewService(ctx, source, func(input string) error {
		_, err := validateMCPWorkflow(input)
		return err
	}, func(ctx context.Context, input api.Revision, id string) api.Run {
		return runMonitoredMCPWorkflow(ctx, client, input, id, target, worker.Root)
	}, func() (string, error) {
		return runID, nil
	})
	service.UseWorkflowWorker(worker)
	validation := service.Validate(api.ValidateRequest{YAML: source})
	review, problem := service.Revision(validation.RevisionID)
	if problem != nil || review.Worker != worker || review.YAML != source {
		t.Fatalf("unexpected workflow review: %+v, %v", review, problem)
	}
	if _, problem = service.Approve(api.ApprovalRequest{RevisionID: review.ID}); problem == nil {
		t.Fatal("approval accepted without the worker-bound review digest")
	}
	approval, problem := service.Approve(api.ApprovalRequest{RevisionID: review.ID, Digest: review.Digest})
	if problem != nil {
		t.Fatal(problem)
	}
	started, problem := service.Start(api.StartRequest{RevisionID: review.ID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "fixture"})
	if problem != nil || started.ID != runID {
		t.Fatalf("unexpected start: %+v, %v", started, problem)
	}
	service.Wait()
	result, problem := service.Get(started.ID)
	if problem != nil || result.Status != "succeeded" || result.Output != "monitor-marker\n" || submissions.Load() != 1 {
		t.Fatalf("unexpected result after %d submissions: %+v, %v", submissions.Load(), result, problem)
	}
}
