//go:build linux

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPEnvironmentDefinitionReviewAndSave(t *testing.T) {
	const callerToken = "fixture-environment-caller-000000000000"
	const operatorToken = "fixture-environment-operator-000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	workspace := t.TempDir()
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["environments","environments.write","environments.apply"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	arguments := []string{"--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config,
		"--run-store", filepath.Join(t.TempDir(), "owner-run-state")}
	base, shutdown := startWorkflowMCPTestServer(t, ctx, arguments...)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := connectWorkflowMCP(t, ctx, base, callerToken)
	defer session.Close()
	const source = "schema: dockpipe.environment/v1\nname: fixture\nkind: container\nprovision:\n  workflow: harmless\n"
	validated, err := caller.ValidateEnvironment(ctx, api.EnvironmentSource{YAML: source})
	if err != nil || validated.Name != "fixture" || validated.Kind != "container" {
		t.Fatalf("unexpected validated environment: %+v, %v", validated, err)
	}
	ref := api.EnvironmentReference{Path: "environment.yaml"}
	created := callWorkflowMCP[struct{ Result api.EnvironmentDocument }](t, ctx, session, "dockpipe.environment.save", api.EnvironmentSave{Reference: ref, YAML: source}).Result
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
	if err != nil || operatorView.YAML != source || operatorView.Kind != "dockpipe-environment-apply" || operatorView.Command == nil || operatorView.Worker.Node == "" {
		t.Fatalf("operator could not review the exact environment and worker: %+v, %v", operatorView, err)
	}
	_, err = caller.PrepareCommand(ctx, api.CommandRequest{Arguments: []string{"doctor"}})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)

	changed := strings.Replace(source, "harmless", "other", 1)
	next, err := caller.SaveEnvironment(ctx, api.EnvironmentSave{Reference: ref, YAML: changed, Revision: created.Revision})
	if err != nil || next.YAML != changed || next.SHA256 == created.SHA256 {
		t.Fatalf("reviewed edit did not save: %+v, %v", next, err)
	}
	_, err = caller.SaveEnvironment(ctx, api.EnvironmentSave{Reference: ref, YAML: source, Revision: created.Revision})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	_, err = caller.PrepareEnvironmentApply(ctx, api.EnvironmentApply{Reference: ref, SHA256: created.SHA256})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	if _, err := readReviewedEnvironment(filepath.Join(workspace, ref.Path), workspace, created.SHA256); err == nil {
		t.Fatal("the native apply path accepted YAML changed after approval")
	}
	if read, err := readReviewedEnvironment(filepath.Join(workspace, ref.Path), workspace, next.SHA256); err != nil || read.Provision == nil || read.Provision.Workflow != "other" {
		t.Fatalf("native apply did not resolve the reviewed environment: %+v, %v", read, err)
	}
	if err := os.Symlink(filepath.Join(workspace, ref.Path), filepath.Join(workspace, "linked.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := caller.EnvironmentShow(ctx, api.EnvironmentReference{Path: "linked.yaml"}); err == nil {
		t.Fatal("environment show accepted a workspace symlink")
	}
	if _, err := caller.ValidateEnvironment(ctx, api.EnvironmentSource{YAML: strings.Replace(source, "container", managedenvironment.AccessPolicy, 1)}); err == nil {
		t.Fatal("environment validation accepted an invalid access policy")
	}
	shutdown()
	restarted, _ := startWorkflowMCPTestServer(t, ctx, arguments...)
	operator = api.NewClient(restarted, operatorToken, nil)
	retained, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || retained.YAML != source || retained.Worker != operatorView.Worker {
		t.Fatalf("run store did not retain the exact environment review: %+v, %v", retained, err)
	}
	_, err = operator.Approve(ctx, api.ApprovalRequest{RevisionID: retained.ID, Digest: retained.Digest})
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
}
