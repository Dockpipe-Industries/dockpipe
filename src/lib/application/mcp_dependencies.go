package application

import (
	"context"
	"net/http"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain/dependency"
	lifecycleio "dockpipe/src/lib/infrastructure/dependencylifecycle"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPDependencyReview(registry workflowapi.Capabilities, workspace string) error {
	err := workflowapi.Register(registry, "dockpipe.dependency.assess",
		"Assess a supplied dependency inventory report using DockPipe's native review rules.",
		func(_ context.Context, input api.DependencyAssessmentRequest) (dependency.InventoryAssessment, error) {
			assessment, err := dependency.AssessInventory(input.Inventory, time.Now())
			if err != nil {
				return dependency.InventoryAssessment{}, &api.APIError{Status: http.StatusBadRequest, Message: err.Error()}
			}
			return assessment, nil
		})
	if err != nil {
		return err
	}

	err = workflowapi.Register(registry, "dockpipe.dependency.plan",
		"Build a non-executable dependency change plan from a supplied inventory report.",
		func(_ context.Context, input api.DependencyPlanRequest) (dependency.DryRunPlan, error) {
			policy := input.Policy
			if policy == "" {
				policy = dependency.PolicyManual
			}
			plan, err := dependency.BuildDryRunPlan(input.Inventory, policy, input.Pin, time.Now())
			if err != nil {
				return dependency.DryRunPlan{}, &api.APIError{Status: http.StatusBadRequest, Message: err.Error()}
			}
			return plan, nil
		})
	if err != nil {
		return err
	}

	return workflowapi.Register(registry, "dockpipe.dependency.provider.inspect",
		"Inspect the version and inventory readiness of an exact resolver in the serving workspace.",
		func(ctx context.Context, input api.DependencyProviderRequest) (dependency.ProviderIdentity, error) {
			if !dependency.ValidLifecycleIdentifier(input.Resolver) {
				return dependency.ProviderIdentity{}, &api.APIError{Status: http.StatusBadRequest, Message: "an exact dependency resolver name is required"}
			}
			identity, err := lifecycleio.InspectProvider(ctx, workspace, input.Resolver)
			if ctx.Err() != nil {
				return dependency.ProviderIdentity{}, ctx.Err()
			}
			if err != nil {
				return dependency.ProviderIdentity{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "the selected resolver has no available versioned inventory workflow"}
			}
			return identity, nil
		})

}
