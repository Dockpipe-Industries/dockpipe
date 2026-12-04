package workflowapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRunStoreRemovesExpiredArtifactPayload(t *testing.T) {
	store, service := openWorkflowTestStore(t, filepath.Join(t.TempDir(), "state"), t.TempDir(), func(context.Context, api.Revision, string) api.Run {
		return api.Run{Status: "succeeded"}
	})
	defer store.Close()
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
	service.Wait()
	path, err := store.artifactPath(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("artifact was not published: %v", err)
	}

	expired := service.runs[run.ID]
	expired.expiresAt = time.Now().Add(-time.Second)
	service.runs[run.ID] = expired
	_, _, failure = service.ArtifactResult(run.ID)
	if failure == nil || failure.Status != http.StatusNotFound {
		t.Fatalf("an expired artifact was visible: %v", failure)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the expired artifact payload remained on disk: %v", err)
	}
}
