package application

import (
	"context"
	"net/http"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/domain/dependency"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPDependencyReview(registry workflowapi.Capabilities) error {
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

	return workflowapi.Register(registry, "dockpipe.dependency.plan",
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
}
