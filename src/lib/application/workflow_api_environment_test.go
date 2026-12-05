//go:build linux

package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTEnvironmentDefinitionReviewAndSave(t *testing.T) {
	const callerToken = "fixture-environment-caller-000000000000"
	const operatorToken = "fixture-environment-operator-000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	workspace := t.TempDir()
	workflowDir := filepath.Join(workspace, "workflows", "harmless")
	if err := os.MkdirAll(workflowDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "dockpipe.config.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workflowDir, "config.yml"), []byte("name: harmless\nsteps: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["environments","environments.write","environments.apply"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	arguments := []string{"--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config,
		"--run-store", filepath.Join(t.TempDir(), "owner-run-state")}
	base, shutdown := startWorkflowAPITestServer(t, ctx, arguments...)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := api.NewClient(base, callerToken, nil)
	const source = "schema: dockpipe.environment/v1\nname: fixture\nkind: container\nprovision:\n  workflow: harmless\n"
	validated, err := caller.ValidateEnvironment(ctx, api.EnvironmentSource{YAML: source})
	if err != nil || validated.Name != "fixture" || validated.Kind != "container" {
		t.Fatalf("unexpected validated environment: %+v, %v", validated, err)
	}
	ref := api.EnvironmentReference{Path: "environment.yaml"}
	created := callWorkflowCapability[api.EnvironmentDocument](t, ctx, session, "dockpipe.environment.save", api.EnvironmentSave{Reference: ref, YAML: source})
	if created.YAML != source || created.Revision == "" || created.SHA256 == "" {
		t.Fatalf("unexpected saved environment: %+v", created)
	}
	status, err := caller.EnvironmentStatus(ctx, ref)
	if err != nil || status.Reason != "no-runtime-record" || status.InstanceID != "" {
		t.Fatalf("unexpected initial runtime observation: %+v, %v", status, err)
	}
	review, err := caller.PrepareEnvironmentApply(ctx, api.EnvironmentApply{Reference: ref, SHA256: created.SHA256})
	if err != nil || review.RevisionID == "" {
		t.Fatalf("could not prepare reviewed environment: %+v, %v", review, err)
	}
	operatorView, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || operatorView.YAML != source || operatorView.Kind != "dockpipe-environment-apply" || operatorView.Command == nil || operatorView.Worker.Node == "" ||
		operatorView.ProvisioningWorkflow == nil || operatorView.ProvisioningWorkflow.Locator != filepath.Join(workflowDir, "config.yml") {
		t.Fatalf("operator could not review the exact environment and worker: %+v, %v", operatorView, err)
	}
	workflow, err := caller.Validate(ctx, api.ValidateRequest{YAML: workflowAPIFixture})
	if err != nil || workflow.RevisionID == "" {
		t.Fatalf("ordinary workflow validation failed: %+v, %v", workflow, err)
	}
	_, err = caller.ApplyEnvironment(ctx, api.StartRequest{RevisionID: workflow.RevisionID, Target: "local", IdempotencyKey: "wrong-kind"})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	_, err = caller.PrepareCommand(ctx, api.CommandRequest{Arguments: []string{"doctor"}})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)

	changed := strings.Replace(source, "harmless", "other", 1)
	next, err := caller.SaveEnvironment(ctx, api.EnvironmentSave{Reference: ref, YAML: changed, Revision: created.Revision})
	if err != nil || next.YAML != changed || next.SHA256 == created.SHA256 {
		t.Fatalf("reviewed edit did not save: %+v, %v", next, err)
	}
	_, err = caller.SaveEnvironment(ctx, api.EnvironmentSave{Reference: ref, YAML: source, Revision: created.Revision})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	_, err = caller.SaveEnvironment(ctx, api.EnvironmentSave{Reference: ref, YAML: source})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	_, err = caller.PrepareEnvironmentApply(ctx, api.EnvironmentApply{Reference: ref, SHA256: created.SHA256})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	if _, err := readReviewedEnvironment(filepath.Join(workspace, ref.Path), workspace, created.SHA256); err == nil {
		t.Fatal("the native apply path accepted YAML changed after approval")
	}
	if read, err := readReviewedEnvironment(filepath.Join(workspace, ref.Path), workspace, next.SHA256); err != nil || read.Provision == nil || read.Provision.Workflow != "other" {
		t.Fatalf("native apply did not resolve the reviewed environment: %+v, %v", read, err)
	}
	shown, err := caller.EnvironmentShow(ctx, ref)
	if err != nil || !reflect.DeepEqual(shown, next) {
		t.Fatalf("REST show did not return the saved definition: %+v, %v", shown, err)
	}
	if err := os.Symlink(filepath.Join(workspace, ref.Path), filepath.Join(workspace, "linked.yaml")); err != nil {
		t.Fatal(err)
	}
	_, err = caller.EnvironmentShow(ctx, api.EnvironmentReference{Path: "linked.yaml"})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	_, err = caller.ValidateEnvironment(ctx, api.EnvironmentSource{YAML: strings.Replace(source, "container", managedenvironment.AccessPolicy, 1)})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	shutdown()
	restarted, _ := startWorkflowAPITestServer(t, ctx, arguments...)
	operator = api.NewClient(restarted, operatorToken, nil)
	retained, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || !reflect.DeepEqual(retained, operatorView) {
		t.Fatalf("run store did not retain the exact environment review: %+v, %v", retained, err)
	}
	_, err = operator.Approve(ctx, api.ApprovalRequest{RevisionID: retained.ID, Digest: retained.Digest})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	var problem *api.APIError
	if !errors.As(err, &problem) || !strings.Contains(problem.Message, "the worker changed") {
		t.Fatalf("expected the restarted worker to require a fresh review: %v", err)
	}
}

func TestRESTEnvironmentDraftMatchesCLIGenerator(t *testing.T) {
	const token = "fixture-environment-draft-000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-draft-operator-000000000000000")
	workspace := t.TempDir()
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["environments"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, token, nil)
	session := api.NewClient(base, token, nil)

	cpus := uint(6)
	for _, fixture := range []struct {
		name  string
		input managedenvironment.GenerateRequest
		args  []string
	}{
		{
			name:  "VM preset with CPU override",
			input: managedenvironment.GenerateRequest{Name: "fixture-vm", Kind: "vm", Preset: "ubuntu", VM: &managedenvironment.VMOptions{CPUs: &cpus}},
			args:  []string{"--name", "fixture-vm", "--kind", "vm", "--preset", "ubuntu", "--cpus", "6"},
		},
		{
			name: "container preset with explicit startup",
			input: managedenvironment.GenerateRequest{
				Name: "fixture-container", Kind: "container", Preset: "ubuntu",
				Container: &managedenvironment.Container{Startup: "image", ReadOnly: true},
			},
			args: []string{"--name", "fixture-container", "--kind", "container", "--preset", "ubuntu", "--startup", "image", "--read-only"},
		},
		{
			name: "workflow-backed VM",
			input: managedenvironment.GenerateRequest{
				Name: "fixture-workflow", Kind: "vm", StorageProfile: "demo-storage",
				Provision: &managedenvironment.Workflow{Workflow: "fixture-build", Package: "fixture-tools"},
			},
			args: []string{"--name", "fixture-workflow", "--kind", "vm", "--workflow", "fixture-build", "--package", "fixture-tools", "--storage-profile", "demo-storage"},
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			yaml, err := captureStdout(t, func() error {
				return cmdEnvironment(append([]string{"generate"}, fixture.args...), nil)
			})
			if err != nil {
				t.Fatal(err)
			}
			draft, err := sdk.GenerateEnvironment(ctx, fixture.input)
			digest := sha256.Sum256([]byte(draft.YAML))
			if err != nil || strings.TrimSpace(draft.YAML) != yaml || draft.SHA256 != hex.EncodeToString(digest[:]) {
				t.Fatalf("REST draft differs from CLI: %+v, %v\nCLI: %s", draft, err, yaml)
			}
			if fixture.input.VM != nil && fixture.input.VM.CPUs != nil {
				wantCPUs := *fixture.input.VM.CPUs
				if draft.Definition.VM == nil || draft.Definition.VM.CPUs != wantCPUs {
					t.Fatalf("REST draft did not preserve the requested %d CPUs: %+v", wantCPUs, draft.Definition.VM)
				}
			}
			fromCapability := callWorkflowCapability[api.EnvironmentDraft](t, ctx, session, "dockpipe.environment.generate", fixture.input)
			if !reflect.DeepEqual(fromCapability, draft) {
				t.Fatalf("REST capability draft differs from REST: %+v", fromCapability)
			}
			if got, err := sdk.ValidateEnvironment(ctx, api.EnvironmentSource{YAML: draft.YAML}); err != nil || !reflect.DeepEqual(got, draft.Definition) {
				t.Fatalf("generated definition could not round-trip: %+v, %v", got, err)
			}
		})
	}

	zero := uint(0)
	_, err := sdk.GenerateEnvironment(ctx, managedenvironment.GenerateRequest{
		Name: "invalid", Kind: "vm", Preset: "ubuntu", VM: &managedenvironment.VMOptions{CPUs: &zero},
	})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	entries, err := os.ReadDir(workspace)
	if err != nil || len(entries) != 0 {
		t.Fatalf("generation wrote to the configured workspace: %v, %v", entries, err)
	}
}
