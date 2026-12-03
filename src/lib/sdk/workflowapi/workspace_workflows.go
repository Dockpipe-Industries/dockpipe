package workflowapi

import (
	"context"
	"net/http"
)

type WorkspaceWorkflowRequest struct {
	Path string `json:"path" jsonschema:"Workflow YAML path relative to the configured workspace"`
}

type WorkspaceWorkflowValidation struct {
	Path        string             `json:"path"`
	Digest      string             `json:"digest,omitempty"`
	Name        string             `json:"name,omitempty"`
	Steps       []WorkflowPlanStep `json:"steps,omitempty"`
	Diagnostics []string           `json:"diagnostics"`
}

// ValidateWorkspaceWorkflow reads the saved source and its scoped imports
// without issuing an approval or creating a runnable revision.
func (client *Client) ValidateWorkspaceWorkflow(ctx context.Context, request WorkspaceWorkflowRequest) (WorkspaceWorkflowValidation, error) {
	var result WorkspaceWorkflowValidation
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.workflow.workspace.validate", request, &result)
	return result, err
}
