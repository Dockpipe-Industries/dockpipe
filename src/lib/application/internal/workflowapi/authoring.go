package workflowapi

import (
	"context"
	"encoding/json"
	"net/http"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/domain/workflowdocument"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerMCPWorkflowAuthoring(server *mcp.Server, sdk *api.Client) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.workflow.plan", Description: "Preview the ordered steps and exact worker of a validated inline host workflow revision.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input api.RevisionRequest) (*mcp.CallToolResult, api.WorkflowPlan, error) {
		result, err := sdk.WorkflowPlan(ctx, input.RevisionID)
		return nil, result, toolError(err)
	})
	documentSchema, err := inputSchema[workflowdocument.WorkflowDocumentRequest]()
	if err != nil {
		panic(err)
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "dockpipe.workflow.document.edit", Description: "Read or edit a YAML buffer with the Workflow Studio editor. Returns the edited source and document without saving or executing.",
		InputSchema: documentSchema,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input workflowdocument.WorkflowDocumentRequest) (*mcp.CallToolResult, *workflowdocument.WorkflowDocumentResult, error) {
		result, err := sdk.EditWorkflowDocument(ctx, input)
		return nil, result, toolError(err)
	})

}

func registerWorkflowAuthoringRoutes(mux *http.ServeMux, service *Service, callerToken, operatorToken string) {
	mux.Handle("GET /api/v1/workflow-plans/{id}", authenticatedTokens(
		identifiedOperation(http.StatusOK, service.workflowPlan), callerToken, operatorToken,
	))
	mux.Handle("POST /api/v1/workflow-documents", authenticated(callerToken, operation(http.StatusOK, editWorkflowDocument)))
}

func editWorkflowDocument(input workflowdocument.WorkflowDocumentRequest) (json.RawMessage, *api.APIError) {
	result, err := workflowdocument.EditWorkflowDocument(input)
	if err != nil {
		return nil, problem(http.StatusUnprocessableEntity, err.Error())
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, problem(http.StatusUnprocessableEntity, "the workflow document cannot be represented as JSON")
	}
	if len(encoded) > 9<<20 {
		return nil, problem(http.StatusUnprocessableEntity, "the workflow document response exceeds its limit")
	}
	return encoded, nil
}

func (service *Service) workflowPlan(id string) (api.WorkflowPlan, *api.APIError) {
	revision, failure := service.Revision(id)
	if failure != nil {
		return api.WorkflowPlan{}, failure
	}
	if revision.Command != nil || revision.PairedProfile != nil {
		return api.WorkflowPlan{}, problem(http.StatusUnprocessableEntity, "a workflow revision is required")
	}

	var workflow *domain.Workflow
	var err error
	if revision.WorkspaceDelivery != nil {
		workflow, err = infrastructure.ParseWorkspaceWorkflowBundle(revision.WorkspaceDelivery.Bundle)
	} else {
		workflow, err = infrastructure.ValidateInlineWorkflow([]byte(revision.YAML))
	}
	if err != nil {
		return api.WorkflowPlan{}, problem(http.StatusUnprocessableEntity, "the retained revision no longer validates")
	}
	plan := api.WorkflowPlan{
		RevisionID: revision.ID, Digest: revision.Digest, Name: workflow.Name, Worker: revision.Worker,
		Artifacts: revision.Artifacts,
	}
	if revision.WorkspaceDelivery != nil && revision.WorkspaceDelivery.Bundle.TestScript != "" {
		plan.TestScript = revision.WorkspaceDelivery.Bundle.TestScript
		plan.Steps = []api.WorkflowPlanStep{}
	} else {
		plan.Steps = WorkflowPlanSteps(workflow)
	}
	return plan, nil
}

func WorkflowPlanSteps(workflow *domain.Workflow) []api.WorkflowPlanStep {
	steps := make([]api.WorkflowPlanStep, 0, len(workflow.Steps))
	for index, step := range workflow.Steps {
		steps = append(steps, api.WorkflowPlanStep{
			Position: index + 1, ID: step.ID, Name: step.DisplayName(index), Kind: step.Kind,
		})
	}
	return steps
}
