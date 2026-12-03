package workflowapi

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestPairedProfileKeepsBrokerAndRunAcrossRestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "owner-state")
	workspace := t.TempDir()
	var executions atomic.Int32
	execute := func(_ context.Context, revision api.Revision, _ string) api.Run {
		executions.Add(1)
		return api.Run{Status: "succeeded", Output: revision.PairedProfile.Profile}
	}
	store, service := openWorkflowTestStore(t, root, workspace, execute)
	service.EnablePairedProfiles()

	review := api.PairedProfileReview{
		PairedProfileRequest: api.PairedProfileRequest{
			Target:  contract.FeatureTarget{Node: "fixture-worker", Fingerprint: strings.Repeat("1", 64), Generation: strings.Repeat("2", 64)},
			Profile: "fixture-version", Arguments: []string{"--version"},
		},
		BrokerFingerprint: strings.Repeat("3", 64),
	}
	validated := service.PreparePairedProfile(review)
	review.Arguments[0] = "--help"
	approved, failure := service.Approve(api.ApprovalRequest{RevisionID: validated.RevisionID, Digest: validated.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	request := api.StartRequest{RevisionID: validated.RevisionID, Target: "paired", ApprovalID: approved.ID, IdempotencyKey: "paired-fixture"}
	run, failure := service.Start(request)
	if failure != nil {
		t.Fatal(failure)
	}
	service.Wait()
	store.Close()

	store, service = openWorkflowTestStore(t, root, workspace, execute)
	defer store.Close()
	retried, failure := service.Start(request)
	if failure != nil || retried.ID != run.ID || retried.Output != review.Profile || executions.Load() != 1 {
		t.Fatalf("retained paired result changed or re-executed: %+v, %v", retried, failure)
	}
	persisted, failure := service.Revision(validated.RevisionID)
	if failure != nil || persisted.PairedProfile == nil || len(persisted.PairedProfile.Arguments) != 1 ||
		persisted.PairedProfile.Arguments[0] != "--version" ||
		persisted.PairedProfile.ProfileArgvSHA256 != contract.InstalledCLIArgumentsDigest([]string{"--version"}) {
		t.Fatalf("restored paired argv changed: %+v, %v", persisted, failure)
	}
	fingerprint, paired := service.PairedProfileBroker(run.ID)
	if !paired || fingerprint != review.BrokerFingerprint {
		t.Fatalf("restored run lost its broker identity: %q", fingerprint)
	}
	renewed, failure := service.Approve(api.ApprovalRequest{RevisionID: validated.RevisionID, Digest: validated.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	request.ApprovalID, request.IdempotencyKey = renewed.ID, "new-key"
	_, failure = service.Start(request)
	if failure == nil || failure.Status != http.StatusForbidden {
		t.Fatalf("disabled paired profile support accepted another run: %v", failure)
	}
}
