package application

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPPackageWorkflow(registry workflowapi.Capabilities, workspace string, service *workflowapi.Service) error {
	return workflowapi.Register(registry, "dockpipe.workflow.package.prepare_run",
		"Prepare an installed user package workflow and bind its archive digest for approval and local monitored execution.",
		func(ctx context.Context, input api.PackageWorkflowRunRequest) (api.Validation, error) {
			if !filepath.IsAbs(input.Archive) || len(input.Archive) > 4096 || !infrastructure.ValidReviewedPackageWorkflowEntry(input.Entry) ||
				input.ArchiveSHA256 != "" && !validReviewedWorkspaceWorkflowDigest(input.ArchiveSHA256) {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an installed archive, workflow entry and optional SHA-256 digest"}
			}

			var prepared api.Validation
			err := infrastructure.WithReviewedUserPackageWorkflow(ctx, input.Archive, input.Entry, input.ArchiveSHA256,
				func(_ string, digest string, _ *domain.Workflow) error {
					arguments := []string{"workflow", "run-package-reviewed", "--archive", input.Archive,
						"--entry", input.Entry, "--workdir", workspace, "--expected-sha256", digest}
					prepared = service.PrepareCommand(api.CommandRequest{Arguments: arguments})
					return nil
				})
			if errors.Is(err, infrastructure.ErrReviewedPackageChanged) {
				return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: err.Error()}
			}
			if err != nil {
				return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "the installed user workflow archive or its selected entry could not be reviewed"}
			}
			return prepared, nil
		})
}
