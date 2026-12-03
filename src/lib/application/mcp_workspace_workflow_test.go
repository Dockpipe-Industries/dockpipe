//go:build linux

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPWorkspaceWorkflowValidationMatchesCLI(t *testing.T) {
	const token = "fixture-workspace-workflow-caller-000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-workspace-workflow-operator-000000")

	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	write := func(path, yaml string) {
		t.Helper()
		fullPath := filepath.Join(workspace, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fullPath, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("capabilities.json", `{"enable":["workflows.read"]}`)
	write("dockpipe.config.json", "{}")
	write("project/config.yml", "name: saved-fixture\nimports: [steps.yml]\n")
	write("project/steps.yml", "steps: [{id: imported, kind: host, cmd: 'printf fixture'}]\n")
	write("project/invalid.yml", "name: invalid-fixture\nsteps: []\nnot_a_dockpipe_field: true\n")
	write("../outside.yml", "steps: [{id: outside, kind: host, cmd: 'printf outside'}]\n")
	write("project/escape.yml", "name: escape-fixture\nimports: [../../outside.yml]\n")
	link := filepath.Join(workspace, "project", "linked.yml")
	if err := os.Symlink(filepath.Join(root, "outside.yml"), link); err != nil {
		t.Fatal(err)
	}
	write("project/symlink.yml", "name: symlink-fixture\nimports: [linked.yml]\n")

	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows",
		"--capabilities-file", filepath.Join(workspace, "capabilities.json"))
	sdk := api.NewClient(base, token, nil)
	session := connectWorkflowMCP(t, ctx, base, token)
	defer session.Close()

	request := api.WorkspaceWorkflowRequest{Path: "project/config.yml"}
	if err := cmdWorkflowValidate(filepath.Join(workspace, request.Path)); err != nil {
		t.Fatalf("CLI rejected the workspace fixture: %v", err)
	}
	page := callWorkflowMCP[struct {
		Result api.WorkspaceWorkflowValidation
	}](t, ctx, session, "dockpipe.workflow.workspace.validate", request).Result
	direct, err := sdk.ValidateWorkspaceWorkflow(ctx, request)
	if err != nil || !reflect.DeepEqual(page, direct) || page.Name != "saved-fixture" || len(page.Digest) != 64 ||
		len(page.Diagnostics) != 0 || len(page.Steps) != 1 || page.Steps[0].ID != "imported" {
		t.Fatalf("workspace import was not validated consistently: %+v, %+v, %v", page, direct, err)
	}
	write("project/steps.yml", "steps: [{id: imported, kind: host, cmd: 'printf changed'}]\n")
	changed, err := sdk.ValidateWorkspaceWorkflow(ctx, request)
	if err != nil || len(changed.Digest) != 64 || changed.Digest == page.Digest {
		t.Fatalf("changing imported bytes did not change the validation digest: %+v, %v", changed, err)
	}

	invalidPath := "project/invalid.yml"
	cliError := cmdWorkflowValidate(filepath.Join(workspace, invalidPath))
	invalid, err := sdk.ValidateWorkspaceWorkflow(ctx, api.WorkspaceWorkflowRequest{Path: invalidPath})
	if err != nil || cliError == nil || len(invalid.Diagnostics) != 1 || invalid.Diagnostics[0] != cliError.Error() || invalid.Digest != "" {
		t.Fatalf("saved workflow validation differed from CLI schema checks: %+v, %v, %v", invalid, err, cliError)
	}
	for _, file := range []string{"project/escape.yml", "project/symlink.yml", "project/linked.yml"} {
		blocked, err := sdk.ValidateWorkspaceWorkflow(ctx, api.WorkspaceWorkflowRequest{Path: file})
		if err != nil || len(blocked.Diagnostics) != 1 || blocked.Digest != "" ||
			(!strings.Contains(blocked.Diagnostics[0], "outside") && !strings.Contains(blocked.Diagnostics[0], "escapes")) {
			t.Fatalf("workspace validation accepted an outside source %q: %+v, %v", file, blocked, err)
		}
	}
	_, err = sdk.ValidateWorkspaceWorkflow(ctx, api.WorkspaceWorkflowRequest{Path: "../outside.yml"})
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	unknown := api.NewClient(base, "fixture-invalid-token", nil)
	_, err = unknown.ValidateWorkspaceWorkflow(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)

	_, err = sdk.Revision(ctx, page.Digest)
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
}
