package workflowapi

import (
	"context"
	"net/http"
	"net/url"

	"dockpipe/src/lib/domain/workflowdocument"
)

type WorkflowPlan struct {
	TestScript string             `json:"test_script,omitempty"`
	RevisionID string             `json:"revision_id"`
	Digest     string             `json:"digest"`
	Name       string             `json:"name,omitempty"`
	Worker     WorkflowWorker     `json:"worker,omitzero"`
	Steps      []WorkflowPlanStep `json:"steps"`
	Artifacts  []string           `json:"artifacts,omitempty"`
}

type WorkflowPlanStep struct {
	Position int    `json:"position"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

func (client *Client) WorkflowPlan(ctx context.Context, id string) (WorkflowPlan, error) {
	var plan WorkflowPlan
	err := client.call(ctx, http.MethodGet, "/workflow-plans/"+url.PathEscape(id), nil, &plan)
	return plan, err
}

// EditWorkflowDocument transforms an in-memory YAML document using the same
// operation as the Workflow Studio. The caller owns the returned source.
func (client *Client) EditWorkflowDocument(ctx context.Context, request workflowdocument.WorkflowDocumentRequest) (*workflowdocument.WorkflowDocumentResult, error) {
	var result *workflowdocument.WorkflowDocumentResult
	err := client.call(ctx, http.MethodPost, "/workflow-documents", request, &result)
	return result, err
}
