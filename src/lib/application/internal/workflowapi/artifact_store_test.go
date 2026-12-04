package workflowapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRunStoreRejectsProspectiveArtifactOutsideApprovedSelection(t *testing.T) {
	store, service := openWorkflowTestStore(t, filepath.Join(t.TempDir(), "state"), t.TempDir(), nil)
	defer store.Close()

	const id = "recovering-run"
	path, err := store.artifactPath(id)
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string][]byte{"unreviewed.txt": []byte("unreviewed output")}
	if err := infrastructure.WritePrivateJSONExclusive(path, payload); err != nil {
		t.Fatal(err)
	}
	service.RetainArtifacts(func(context.Context, string) (map[string][]byte, error) {
		t.Error("recovery requested another copy despite an invalid private payload")
		return nil, nil
	}, nil)

	if digest, err := service.retainArtifacts(id, []string{"report.txt"}, true); err == nil || digest != "" {
		t.Fatalf("recovery accepted a payload outside the approved selection: %q, %v", digest, err)
	}
}

func TestRunStoreRetriesExpiredArtifactCleanup(t *testing.T) {
	store, service := openWorkflowTestStore(t, filepath.Join(t.TempDir(), "state"), t.TempDir(), func(context.Context, api.Revision, string) api.Run {
		return api.Run{Status: "succeeded"}
	})
	defer store.Close()
	defer service.Wait()
	service.RetainArtifacts(func(context.Context, string) (map[string][]byte, error) {
		return map[string][]byte{"report.txt": []byte("report")}, nil
	}, nil)
	revision := service.Validate(api.ValidateRequest{YAML: "workflow", Artifacts: []string{"report.txt"}})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: revision.RevisionID, Digest: revision.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	run, failure := service.Start(api.StartRequest{RevisionID: revision.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "report"})
	if failure != nil {
		t.Fatal(failure)
	}
	service.workers.Wait()
	path, err := store.artifactPath(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("artifact was not published: %v", err)
	}

	revision = service.Validate(api.ValidateRequest{YAML: "another workflow"})
	approval, failure = service.Approve(api.ApprovalRequest{RevisionID: revision.RevisionID, Digest: revision.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	request := api.StartRequest{RevisionID: revision.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "after-cleanup"}
	directory := filepath.Dir(path)
	suspended := directory + "-suspended"
	if err := os.Rename(directory, suspended); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(directory, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	expired := service.runs[run.ID]
	expired.expiresAt = time.Now().Add(-time.Second)
	service.runs[run.ID] = expired
	_, _, failure = service.ArtifactResult(run.ID)
	if failure == nil || failure.Status != http.StatusNotFound {
		t.Fatalf("an expired artifact was visible: %v", failure)
	}
	if _, failure := service.Get(run.ID); failure == nil || failure.Status != http.StatusNotFound || len(service.List()) != 0 {
		t.Fatalf("the expired run remained visible while cleanup was pending: %v", failure)
	}

	if _, failure := service.Start(request); failure == nil || failure.Status != http.StatusServiceUnavailable {
		t.Fatalf("admitted a run while expiration cleanup was blocked: %v", failure)
	}

	if err := os.Remove(directory); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(suspended, directory); err != nil {
		t.Fatal(err)
	}
	if _, failure := service.Start(request); failure != nil {
		t.Fatalf("admission stayed blocked after expiration cleanup recovered: %v", failure)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the expired artifact payload remained on disk: %v", err)
	}
}
