package workflowapi

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRunStoreRetainsObservedWorkerWithoutASecondBrokerRead(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	workspace := t.TempDir()
	target := contract.FeatureTarget{
		Node: "local-worker", Fingerprint: strings.Repeat("a", 64), Generation: strings.Repeat("b", 64),
	}

	// This test public key starts with an underscore in base64url.
	const callerKey = "_RckOFqgx1tk-3jNYC-h2ZH96_drE8WO1wLqyDXp9hg"

	execute := func(ctx context.Context, _ api.Revision, id string) api.Run {
		job := contract.Job{
			Submission: contract.Submission{
				Target: target, ID: id, Node: target.Node, BundleHash: strings.Repeat("c", 64),
			},
			RequestedBy: callerKey, CreatedAt: time.Now(),
			Status: "success", ResultHash: strings.Repeat("d", 64),
			Result: &contract.Result{Status: "success", Log: "worker output"},
		}
		ObserveTerminalJob(ctx, job)
		return api.Run{Status: "succeeded", Output: job.Result.Log}
	}
	store, service := openWorkflowTestStore(t, root, workspace, execute)
	defer func() { store.Close() }()
	service.UseWorkflowWorker(api.WorkflowWorker{Node: target.Node, Fingerprint: target.Fingerprint, Generation: target.Generation})

	loads := 0
	service.RetainMonitorSummaries(func(context.Context, string) (contract.Job, error) {
		loads++
		return contract.Job{}, errors.New("broker is unavailable after terminal response")
	}, nil)

	review := service.Validate(api.ValidateRequest{YAML: "workflow fixture"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	started, failure := service.Start(api.StartRequest{
		RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "terminal-monitor",
	})
	if failure != nil {
		t.Fatal(failure)
	}
	service.Wait()
	if loads != 0 {
		t.Fatalf("terminal monitor retention made %d extra broker reads", loads)
	}
	store.Close()

	store, service = openWorkflowTestStore(t, root, workspace, execute)
	run, failure := service.Get(started.ID)
	if failure != nil || run.Output != "worker output" {
		t.Fatalf("restart lost the workflow result: %+v, %v", run, failure)
	}
	summary, found := service.RetainedMonitorSummary(started.ID)
	if !found || summary.ID != started.ID || summary.Target != target ||
		summary.RequestedBy != callerKey || summary.Status != "success" || summary.Result == nil || summary.Result.Log != "" {
		t.Fatalf("restart lost the sanitized identity of the terminal worker: %+v", summary)
	}
}
