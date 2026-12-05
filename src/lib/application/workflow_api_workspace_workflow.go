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

func registerWorkspaceWorkflowValidation(registry workflowapi.Capabilities, workspace string) error {
	return workflowapi.Register(registry, "dockpipe.workflow.workspace.validate",
		"Check saved workflow YAML and workspace-local imports. Return diagnostics or a source digest and ordered steps.",
		func(_ context.Context, input api.WorkspaceWorkflowRequest) (api.WorkspaceWorkflowValidation, error) {
			if !validWorkspaceWorkflowPath(input.Path) {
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

func validWorkspaceWorkflowPath(path string) bool {
	return len(path) <= 2048 && contract.SafeRelative(path)
}

func registerWorkspaceWorkflowRun(registry workflowapi.Capabilities, workspace string, service *workflowapi.Service, paired bool) error {
	return workflowapi.Register(registry, "dockpipe.workflow.workspace.prepare_run",
		"Prepare a saved workflow and its exact import digest for operator approval and a monitored run.",
		func(_ context.Context, input api.WorkspaceWorkflowRunRequest) (api.Validation, error) {
			if !validWorkspaceWorkflowPath(input.Path) || !validReviewedWorkspaceWorkflowDigest(input.Digest) {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "a bounded workspace workflow path and digest are required"}
			}
			switch input.Target {
			case "paired":
				if !paired {
					return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "no paired workflow worker is configured"}
				}
				return preparePairedWorkspaceWorkflow(workspace, service, input)
			case "", "host":
				if len(input.Artifacts) != 0 || len(input.Files) != 0 {
					return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "saved host workflows do not accept delivery files or artifact selection"}
				}
			default:
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "target must be host or paired"}
			}
			_, digest, err := infrastructure.ValidateWorkspaceWorkflow(workspace, input.Path)
			if err != nil {
				return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "saved workflow validation failed; refresh its diagnostics"}
			}
			if digest != input.Digest {
				return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "saved workflow changed; validate it again before requesting approval"}
			}
			arguments := []string{"workflow", "run-reviewed", "--path", input.Path, "--workdir", workspace, "--expected-sha256", digest}
			return service.PrepareCommand(api.CommandRequest{Arguments: arguments}), nil
		})
}

func preparePairedWorkspaceWorkflow(workspace string, service *workflowapi.Service, input api.WorkspaceWorkflowRunRequest) (api.Validation, error) {
	if reservedWorkflowCarrier(input.Path) {
		return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "the workspace workflow entry uses a reserved command carrier name"}
	}
	bundle, sourceDigest, err := infrastructure.CaptureWorkspaceWorkflowBundle(workspace, input.Path, infrastructure.WorkspaceDeliverySelection{
		Files: input.Files, Artifacts: input.Artifacts,
	})
	if err != nil {
		return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
	}
	if sourceDigest != input.Digest {
		return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "saved workflow changed; validate it again before requesting approval"}
	}
	bundleDigest, err := bundle.Digest()
	if err != nil {
		return api.Validation{}, err
	}
	return service.PrepareWorkspaceDelivery(api.WorkspaceWorkflowDelivery{
		SourceDigest: sourceDigest, BundleDigest: bundleDigest, Bundle: bundle,
	}), nil
}
