package application

import (
	"errors"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func reviewEnvironmentWorkflow(workspace string, provision managedenvironment.Workflow) (*api.WorkflowSourceReview, error) {
	project, err := domain.FindProjectRootWithDockpipeConfig(workspace)
	if err != nil {
		return nil, err
	}
	var locator string
	if provision.Package == "" {
		locator, err = infrastructure.ResolveWorkflowConfigPathWithWorkdir(project, workspace, provision.Workflow)
	} else {
		locator, err = infrastructure.ResolvePackageWorkflowConfigPath(project, workspace, provision.Workflow, provision.Package)
	}
	if err != nil {
		return nil, err
	}
	_, digest, err := infrastructure.LoadWorkflowRevision(locator, workspace)
	if err != nil {
		return nil, err
	}
	return &api.WorkflowSourceReview{Locator: locator, SHA256: digest}, nil
}

func loadReviewedEnvironmentWorkflow(workspace, locator, expectedDigest string) (func(string) (*domain.Workflow, error), error) {
	if locator == "" || expectedDigest == "" {
		return nil, errors.New("refresh the environment review to bind the provisioning workflow")
	}
	workflow, digest, err := infrastructure.LoadWorkflowRevision(locator, workspace)
	if err != nil {
		return nil, err
	}
	if digest != expectedDigest {
		return nil, errors.New("the provisioning workflow changed after approval")
	}
	return func(selected string) (*domain.Workflow, error) {
		if selected != locator {
			return nil, errors.New("the selected provisioning workflow differs from its review")
		}
		return workflow, nil
	}, nil
}
