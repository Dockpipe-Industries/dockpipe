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

func TestMCPDependencyReviewMatchesCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to the built DockPipe executable")
	}

	const caller = "fixture-dependencies-caller-0000000000"
	const operator = "fixture-dependencies-operator-00000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", caller)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operator)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	workspace := t.TempDir()
	writeMCPPackageWorkflowFile(t, workspace, "capabilities.json", `{"enable":["dependencies.review"]}`)
	address, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "state"))
	sdk := api.NewClient(address, caller, nil)
	session := connectWorkflowMCP(t, ctx, address, caller)
	defer session.Close()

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
	fromMCP := callWorkflowMCP[struct {
		Result dependency.InventoryAssessment
	}](t, ctx, session, "dockpipe.dependency.assess", assessmentRequest).Result
	if err != nil || assessment != wantAssessment || fromMCP != wantAssessment || assessment.Affected != 1 {
		t.Fatalf("dependency assessment differed from CLI: want %+v, REST %+v, MCP %+v, error %v", wantAssessment, assessment, fromMCP, err)
	}

	planRequest := api.DependencyPlanRequest{Inventory: inventory, Pin: "1.0.0"}
	wantPlan := readDependencyCLIResult[dependency.DryRunPlan](t, ctx, executable, "plan", "--report", reportPath, "--dry-run", "--pin", planRequest.Pin)
	plan, err := sdk.PlanDependencyChanges(ctx, planRequest)
	fromMCPPlan := callWorkflowMCP[struct{ Result dependency.DryRunPlan }](t, ctx, session, "dockpipe.dependency.plan", planRequest).Result
	if err != nil || !reflect.DeepEqual(plan, wantPlan) || !reflect.DeepEqual(fromMCPPlan, wantPlan) ||
		plan.Executable || !plan.DryRun || len(plan.Steps) != 1 || plan.Steps[0].Decision != "pin-conflict" {
		t.Fatalf("dependency plan differed from CLI: want %+v, REST %+v, MCP %+v, error %v", wantPlan, plan, fromMCPPlan, err)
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
