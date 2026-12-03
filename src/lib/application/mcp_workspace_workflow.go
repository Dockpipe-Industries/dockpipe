package application

import (
	"context"
	"encoding/json"
	"net/http"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const maxWorkspaceWorkflowPreviewBytes = 20 << 10

func registerMCPWorkspaceWorkflowValidation(registry workflowapi.Capabilities, workspace string) error {
	return workflowapi.Register(registry, "dockpipe.workflow.workspace.validate",
		"Check saved workflow YAML and workspace-local imports. Return diagnostics or a source digest and ordered steps.",
		func(_ context.Context, input api.WorkspaceWorkflowRequest) (api.WorkspaceWorkflowValidation, error) {
			if len(input.Path) > 2048 || !contract.SafeRelative(input.Path) {
				return api.WorkspaceWorkflowValidation{}, &api.APIError{Status: http.StatusBadRequest, Message: "workflow validation requires a bounded workspace-relative path"}
			}
			result := api.WorkspaceWorkflowValidation{Path: input.Path, Diagnostics: []string{}}
			workflow, digest, err := infrastructure.ValidateWorkspaceWorkflow(workspace, input.Path)
			if err != nil {
				result.Diagnostics = append(result.Diagnostics, err.Error())
			} else {
				result.Digest = digest
				result.Name = workflow.Name
				result.Steps = workflowapi.WorkflowPlanSteps(workflow)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				return api.WorkspaceWorkflowValidation{}, err
			}
			if len(encoded) > maxWorkspaceWorkflowPreviewBytes {
				return api.WorkspaceWorkflowValidation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "workflow validation result exceeds the response limit"}
			}
			return result, nil
		})
}
