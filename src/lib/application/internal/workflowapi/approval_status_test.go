package workflowapi

import (
	"context"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestApprovalStatusTracksUnspentReview(t *testing.T) {
	service := NewService(t.Context(), "", func(string) error { return nil }, nil, nil)
	revision := service.Validate(api.ValidateRequest{YAML: "marker"})
	request := api.ApprovalRequest{RevisionID: revision.RevisionID, Digest: revision.Digest}
	check := func(status string) api.ApprovalStatus {
		t.Helper()
		view, failure := service.ApprovalStatus(revision.RevisionID)
		if failure != nil || view.Status != status || view.Digest != revision.Digest || view.RunID != "" {
			t.Fatalf("expected %s review, got %+v, %v", status, view, failure)
		}
		return view
	}

	check("pending")
	approval, failure := service.Approve(request)
	if failure != nil {
		t.Fatal(failure)
	}
	if view := check("approved"); !view.ExpiresAt.Equal(approval.ExpiresAt) {
		t.Fatalf("approval expiration changed: %+v", view)
	}
	if _, failure := service.RevokeApproval(approval.ID); failure != nil {
		t.Fatal(failure)
	}
	check("revoked")

	if _, failure := service.Approve(request); failure != nil {
		t.Fatal(failure)
	}
	record := service.revisions[revision.RevisionID]
	record.approval.expiresAt = time.Now().Add(-time.Second)
	service.revisions[revision.RevisionID] = record
	check("expired")
}

func TestApprovalStatusReportsRetainedConsumption(t *testing.T) {
	service := NewService(t.Context(), "", func(string) error { return nil },
		func(_ context.Context, _ api.Revision, _ string) api.Run {
			return api.Run{Status: "succeeded"}
		}, func() (string, error) {
			return "fixture-approval-run", nil
		})
	revision := service.Validate(api.ValidateRequest{YAML: "marker"})
	approval, failure := service.Approve(api.ApprovalRequest{RevisionID: revision.RevisionID, Digest: revision.Digest})
	if failure != nil {
		t.Fatal(failure)
	}
	run, failure := service.Start(api.StartRequest{
		RevisionID: revision.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: "fixture",
	})
	if failure != nil {
		t.Fatal(failure)
	}
	defer service.Wait()
	view, failure := service.ApprovalStatus(revision.RevisionID)
	if failure != nil || view.Status != "consumed" || view.RunID != run.ID {
		t.Fatalf("expected consumed review for %s, got %+v, %v", run.ID, view, failure)
	}
}
