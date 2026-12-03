package workflowapi

import (
	"net/http"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func (service *Service) ApprovalStatus(revisionID string) (api.ApprovalStatus, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	now := time.Now()
	service.prune(now)
	if service.cleanupErr != nil || service.publicationErr != nil {
		return api.ApprovalStatus{}, problem(http.StatusServiceUnavailable, "workflow state is unavailable")
	}
	record, found := service.revisions[revisionID]
	if !found {
		return api.ApprovalStatus{}, problem(http.StatusNotFound, "validated revision not found")
	}

	view := api.ApprovalStatus{
		RevisionID: revisionID,
		Digest:     record.revision.Digest,
		Worker:     record.revision.Worker,
		Status:     "pending",
	}
	switch {
	case record.approval.id != "":
		view.ExpiresAt = record.approval.expiresAt
		view.Status = "expired"
		if now.Before(view.ExpiresAt) {
			view.Status = "approved"
		}
	case record.approval.revoked:
		view.Status = "revoked"
	default:
		var latest api.Run
		for _, record := range service.runs {
			if record.run.RevisionID == revisionID && record.run.StartedAt.After(latest.StartedAt) {
				latest = record.run
			}
		}
		if latest.ID != "" {
			view.Status = "consumed"
			view.RunID = latest.ID
		} else if record.revision.Worker != service.approvalWorker(record.revision) {
			view.Status = "needs_validation"
		}
	}
	return view, nil
}

func (service *Service) approvalWorker(revision api.Revision) api.WorkflowWorker {
	if revision.PairedProfile != nil {
		// Paired profiles select a worker at preparation time. The signed
		// broker checks that exact worker and profile again at dispatch.
		return revision.Worker
	}
	if revision.Command != nil || IsEmbeddedDelivery(revision) {
		return service.commandWorker
	}
	return service.worker
}
