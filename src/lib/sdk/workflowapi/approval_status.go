package workflowapi

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

type ApprovalStatus struct {
	RevisionID string         `json:"revision_id"`
	Digest     string         `json:"digest"`
	Worker     WorkflowWorker `json:"worker,omitzero"`
	Status     string         `json:"status"`
	ExpiresAt  time.Time      `json:"expires_at,omitzero"`
	RunID      string         `json:"run_id,omitempty"`
}

// ApprovalStatus reads the review handoff without returning an execution approval.
func (client *Client) ApprovalStatus(ctx context.Context, revisionID string) (ApprovalStatus, error) {
	var result ApprovalStatus
	err := client.call(ctx, http.MethodGet, "/approval-requests/"+url.PathEscape(revisionID), nil, &result)
	return result, err
}
