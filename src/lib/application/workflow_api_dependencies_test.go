//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"dockpipe/src/lib/domain/dependency"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTDependencyReviewMatchesCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to the built DockPipe executable")
	}

	const caller = "fixture-dependencies-caller-0000000000"
	const operator = "fixture-dependencies-operator-00000000"
	t.Setenv("DOCKPIPE_API_TOKEN", caller)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operator)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	workspace := t.TempDir()
	writeRESTPackageWorkflowFile(t, workspace, "capabilities.json", `{"enable":["dependencies.review"]}`)
	writeRESTPackageWorkflowFile(t, workspace, "dockpipe.config.json", `{"schema":1,"compile":{"workflows":["authoring"]}}`)
	writeRESTPackageWorkflowFile(t, workspace, "authoring/fixture.provider/package.yml",
		"schema: 1\nkind: resolver\nname: fixture.provider\nversion: 1.0.0\n")
	const providerProfile = "authoring/fixture.provider/profile"
	writeRESTPackageWorkflowFile(t, workspace, providerProfile,
		"DOCKPIPE_DEPENDENCY_LIFECYCLE_PROTOCOL="+dependency.InventorySchema+"\nDOCKPIPE_DEPENDENCY_LIFECYCLE_WORKFLOW=inspect.yml\n")
	writeRESTPackageWorkflowFile(t, workspace, "authoring/fixture.provider/inspect.yml",
		"name: inventory-fixture\nsteps: [{kind: host, cmd: 'touch provider-executed'}]\n")
	address, _ := runRESTFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "state"), filepath.Join(workspace, "capabilities.json"))
	sdk := api.NewClient(address, caller, nil)
	session := api.NewClient(address, caller, nil)

	providerRequest := api.DependencyProviderRequest{Resolver: "fixture.provider"}
	wantProvider := dependency.ProviderIdentity{ID: providerRequest.Resolver, Version: "1.0.0"}
	provider, err := sdk.InspectDependencyProvider(ctx, providerRequest)
	fromCapabilityProvider := callWorkflowCapability[dependency.ProviderIdentity](t, ctx, session,
		"dockpipe.dependency.provider.inspect", providerRequest)
	if err != nil || provider != wantProvider || fromCapabilityProvider != wantProvider {
		t.Fatalf("provider inspection differed across interfaces: typed REST %+v, raw REST %+v, error %v", provider, fromCapabilityProvider, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "provider-executed")); !os.IsNotExist(err) {
		t.Fatalf("provider inspection ran the provider workflow: %v", err)
	}
	_, err = sdk.InspectDependencyProvider(ctx, api.DependencyProviderRequest{Resolver: "../fixture.provider"})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	writeRESTPackageWorkflowFile(t, workspace, "escaped.yml", "name: escaped\n")
	writeRESTPackageWorkflowFile(t, workspace, providerProfile,
		"DOCKPIPE_DEPENDENCY_LIFECYCLE_PROTOCOL="+dependency.InventorySchema+"\nDOCKPIPE_DEPENDENCY_LIFECYCLE_WORKFLOW=../../escaped.yml\n")
	_, err = sdk.InspectDependencyProvider(ctx, providerRequest)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	inventory := dependency.Inventory{
		Schema: dependency.InventorySchema, Provider: dependency.ProviderIdentity{ID: "fixture", Version: "1.0.0"},
		Machine: "local", ObservedAt: time.Now().UTC().Truncate(time.Second),
		Observations: []dependency.Observation{{
			ID: "tool", Dependency: "tool", Location: "/fixture/tool", Method: "fixture",
			InstalledVersion: "1.0.0", ActiveVersion: "1.0.0", ActiveState: "running",
			Assessment: dependency.AdvisoryAssessment{
				Status: "affected", AdvisoryURL: "https://example.invalid/advisory", FixedVersion: "2.0.0",
			},
		}},
	}
	report, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(workspace, "inventory.json")
	if err := os.WriteFile(reportPath, report, 0o600); err != nil {
		t.Fatal(err)
	}

	assessmentRequest := api.DependencyAssessmentRequest{Inventory: inventory}
	anonymous := api.NewClient(address, "invalid-credentials", nil)
	_, err = anonymous.AssessDependencies(ctx, assessmentRequest)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)

	wantAssessment := readDependencyCLIResult[dependency.InventoryAssessment](t, ctx, executable, "assess", "--report", reportPath)
	assessment, err := sdk.AssessDependencies(ctx, assessmentRequest)
	fromCapability := callWorkflowCapability[dependency.InventoryAssessment](t, ctx, session, "dockpipe.dependency.assess", assessmentRequest)
	if err != nil || assessment != wantAssessment || fromCapability != wantAssessment || assessment.Affected != 1 {
		t.Fatalf("dependency assessment differed from CLI: want %+v, typed REST %+v, raw REST %+v, error %v", wantAssessment, assessment, fromCapability, err)
	}

	planRequest := api.DependencyPlanRequest{Inventory: inventory, Pin: "1.0.0"}
	wantPlan := readDependencyCLIResult[dependency.DryRunPlan](t, ctx, executable, "plan", "--report", reportPath, "--dry-run", "--pin", planRequest.Pin)
	plan, err := sdk.PlanDependencyChanges(ctx, planRequest)
	fromCapabilityPlan := callWorkflowCapability[dependency.DryRunPlan](t, ctx, session, "dockpipe.dependency.plan", planRequest)
	if err != nil || !reflect.DeepEqual(plan, wantPlan) || !reflect.DeepEqual(fromCapabilityPlan, wantPlan) ||
		plan.Executable || !plan.DryRun || len(plan.Steps) != 1 || plan.Steps[0].Decision != "pin-conflict" {
		t.Fatalf("dependency plan differed from CLI: want %+v, typed REST %+v, raw REST %+v, error %v", wantPlan, plan, fromCapabilityPlan, err)
	}

	planRequest.Policy = "invalid"
	_, err = sdk.PlanDependencyChanges(ctx, planRequest)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
}

func readDependencyCLIResult[Result any](t *testing.T, ctx context.Context, executable string, arguments ...string) Result {
	t.Helper()
	command := exec.CommandContext(ctx, executable, append([]string{"dependency"}, arguments...)...)
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	var result Result
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatalf("invalid dependency CLI result: %v", err)
	}
	return result
}
