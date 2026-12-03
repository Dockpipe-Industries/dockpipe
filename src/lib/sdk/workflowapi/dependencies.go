package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/domain/dependency"
)

type DependencyAssessmentRequest struct {
	Inventory dependency.Inventory `json:"inventory" jsonschema:"Supplied dependency inventory report to assess"`
}

type DependencyPlanRequest struct {
	Inventory dependency.Inventory    `json:"inventory" jsonschema:"Supplied dependency inventory report to plan against"`
	Policy    dependency.UpdatePolicy `json:"policy,omitempty" jsonschema:"Review policy. Defaults to manual"`
	Pin       string                  `json:"pin,omitempty" jsonschema:"Optional exact version constraint for review"`
}

func (client *Client) AssessDependencies(ctx context.Context, input DependencyAssessmentRequest) (dependency.InventoryAssessment, error) {
	var assessment dependency.InventoryAssessment
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.dependency.assess", input, &assessment)
	return assessment, err
}

func (client *Client) PlanDependencyChanges(ctx context.Context, input DependencyPlanRequest) (dependency.DryRunPlan, error) {
	var plan dependency.DryRunPlan
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.dependency.plan", input, &plan)
	return plan, err
}
