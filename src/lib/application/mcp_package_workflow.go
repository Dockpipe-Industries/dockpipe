package application

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPPackageWorkflow(registry workflowapi.Capabilities, workspace string, service *workflowapi.Service, paired bool) error {
	return workflowapi.Register(registry, "dockpipe.workflow.package.prepare_run",
		"Prepare an installed user package workflow and bind its archive digest for approval and monitored local or paired execution.",
		func(ctx context.Context, input api.PackageWorkflowRunRequest) (api.Validation, error) {
			if !filepath.IsAbs(input.Archive) || len(input.Archive) > 4096 || !infrastructure.ValidReviewedPackageWorkflowEntry(input.Entry) ||
				input.ArchiveSHA256 != "" && !validReviewedWorkspaceWorkflowDigest(input.ArchiveSHA256) {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an installed archive, workflow entry and optional SHA-256 digest"}
			}

			switch input.Target {
			case "paired":
				if !paired {
					return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "no paired workflow worker is configured"}
				}
			case "", "host":
			default:
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "target must be host or paired"}
			}
			if len(input.Dependencies) > contract.MaxBundlePackageDependencies {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "too many package dependency selections"}
			}
			for _, dependency := range input.Dependencies {
				if !filepath.IsAbs(dependency.Archive) || len(dependency.Archive) > 4096 ||
					dependency.SHA256 != "" && !validReviewedWorkspaceWorkflowDigest(dependency.SHA256) {
					return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "select each dependency by installed archive and optional exact SHA-256 digest"}
				}
			}

			var prepared api.Validation
			err := infrastructure.WithReviewedUserPackageWorkflow(ctx, input.Archive, input.Entry, input.ArchiveSHA256,
				func(root, _ string, digest string, _ *domain.Workflow) error {
					if input.Target == "paired" || len(input.Dependencies) != 0 || len(input.Artifacts) != 0 {
						bundle, err := infrastructure.CaptureReviewedPackageDelivery(ctx, root, input.Entry, input.Artifacts, input.Dependencies)
						if err != nil {
							if errors.Is(err, infrastructure.ErrReviewedPackageChanged) {
								return err
							}
							return &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
						}
						bundleDigest, err := bundle.Digest()
						if err != nil {
							return err
						}
						delivery := api.WorkspaceWorkflowDelivery{
							SourceDigest: digest, BundleDigest: bundleDigest, Bundle: bundle,
						}
						if input.Target == "paired" {
							prepared = service.PrepareWorkspaceDelivery(delivery)
						} else {
							prepared = service.PrepareEmbeddedPackage(delivery)
						}
						return nil
					}

					manifest, err := infrastructure.ReviewedPackageWorkflowManifest(root, input.Entry)
					if err != nil {
						return err
					}
					if len(manifest.Depends) != 0 || len(manifest.RequiresResolvers) != 0 {
						return &api.APIError{Status: http.StatusUnprocessableEntity, Message: "select installed archives for the declared package dependencies"}
					}
					arguments := []string{"workflow", "run-package-reviewed", "--archive", input.Archive,
						"--entry", input.Entry, "--workdir", workspace, "--expected-sha256", digest}
					prepared = service.PrepareCommand(api.CommandRequest{Arguments: arguments})
					return nil
				})
			if errors.Is(err, infrastructure.ErrReviewedPackageChanged) {
				return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: err.Error()}
			}
			if err != nil {
				var failure *api.APIError
				if errors.As(err, &failure) {
					return api.Validation{}, failure
				}
				return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "the installed user workflow archive or its selected entry could not be reviewed"}
			}
			return prepared, nil
		})
}
