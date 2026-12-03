package application

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"dockpipe/src/lib/application/internal/clonecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/filepublication"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPPackageClone(registry workflowapi.Capabilities, workspace string, service *workflowapi.Service) error {
	return workflowapi.Register(registry, "dockpipe.package.prepare_clone",
		"Prepare an exact cloneable installed package archive and a new workflow directory for operator approval.",
		func(ctx context.Context, input api.PackageCloneRequest) (api.Validation, error) {
			if !filepublication.SupportsRenameNew() {
				return api.Validation{}, &api.APIError{Status: http.StatusNotImplemented, Message: "atomic reviewed package cloning is unavailable on this host"}
			}
			if !filepath.IsAbs(input.Archive) || len(input.Archive) > 4096 ||
				!infrastructure.ValidReviewedPackageWorkflowEntry(input.Entry) || !clonecmd.SafeDestinationName(input.Name) ||
				input.ArchiveSHA256 != "" && !validReviewedWorkspaceWorkflowDigest(input.ArchiveSHA256) {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an installed archive, entry and new workflow directory name"}
			}

			digest, err := clonecmd.Review(ctx, input.Archive, input.Entry, input.ArchiveSHA256)
			if errors.Is(err, infrastructure.ErrReviewedPackageChanged) {
				return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: err.Error()}
			}
			if err != nil {
				return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
			}

			arguments := []string{"workflow", "clone-package-reviewed", "--archive", input.Archive,
				"--entry", input.Entry, "--expected-sha256", digest, "--workdir", workspace, "--name", input.Name}
			return service.PrepareCommand(api.CommandRequest{Arguments: arguments}), nil
		})
}
