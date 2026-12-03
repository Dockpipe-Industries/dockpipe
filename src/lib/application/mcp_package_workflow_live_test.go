//go:build linux

package application

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/packagebuild"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPackageWorkflowWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-package-workflow-caller-00000000"
	const operatorToken = "fixture-package-workflow-operator-000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())

	source := t.TempDir()
	workspace := t.TempDir()
	writeMCPPackageWorkflowFile(t, source, "package.yml", "schema: 1\nkind: workflow\nname: fixture\nversion: 1.0.0\n")
	writeMCPPackageWorkflowFile(t, source, "config.yml", "name: fixture\nimports: [steps.yml]\n")
	writeMCPPackageWorkflowFile(t, source, "steps.yml", `steps:
  - id: packaged-import
    kind: host
    cmd: |
      cat "$DOCKPIPE_WORKFLOW_DIR/assets/message.txt" > "$DOCKPIPE_WORKDIR/receipt.txt"
      cat "$DOCKPIPE_WORKDIR/receipt.txt"
`)
	const expected = "content from the installed archive\n"
	writeMCPPackageWorkflowFile(t, source, "assets/message.txt", expected)
	archive := filepath.Join(global, "packages", "workflows", "dockpipe-workflow-fixture-1.0.0.tar.gz")
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := packagebuild.WriteDirTarGzWithPrefix(source, archive, "workflows/fixture"); err != nil {
		t.Fatal(err)
	}
	writeMCPPackageWorkflowFile(t, workspace, "capabilities.json", `{"enable":["packages.read"]}`)
	writeMCPPackageWorkflowFile(t, workspace, "dockpipe.config.json", "{}")
	writeMCPPackageWorkflowFile(t, workspace, "workflows/fixture/config.yml",
		"steps: [{kind: host, cmd: 'echo the project copy did not come from the package'}]\n")

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"), "--allow-cli-invocations")
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()

	inventory, err := caller.ListInstalledPackages(ctx, api.PackageInventoryRequest{})
	if err != nil || len(inventory.Packages) != 1 {
		t.Fatalf("SDK did not discover the installed package: %+v, %v", inventory, err)
	}
	selected := inventory.Packages[0]
	if selected.Path != archive || selected.Kind != "workflow" || selected.Name != "fixture" || selected.Version != "1.0.0" {
		t.Fatalf("SDK discovered a different installed archive: %+v", selected)
	}
	locator := infrastructure.FormatTarWorkflowURI(selected.Path, "workflows/fixture/config.yml")
	command := api.CommandRequest{Arguments: []string{"--workflow-file", locator, "--workdir", workspace}}

	prepared := callWorkflowMCP[api.Validation](t, ctx, first, "dockpipe.cli.prepare", command)
	sdkPrepared, err := caller.PrepareCommand(ctx, command)
	if err != nil || prepared.RevisionID == "" || sdkPrepared.RevisionID != prepared.RevisionID || sdkPrepared.Digest != prepared.Digest {
		t.Fatalf("MCP and REST prepared different package commands: %+v / %+v, %v", prepared, sdkPrepared, err)
	}
	reviewed, err := operator.Revision(ctx, prepared.RevisionID)
	if err != nil || reviewed.Command == nil || !slices.Equal(reviewed.Command.Arguments, command.Arguments) || reviewed.Worker.Fingerprint == "" {
		t.Fatalf("operator review omitted the installed archive locator or exact worker: %+v, %v", reviewed, err)
	}

	request := api.StartRequest{RevisionID: prepared.RevisionID, Target: "local", IdempotencyKey: "installed-package"}
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	receipt := filepath.Join(workspace, "receipt.txt")
	if _, err := os.Stat(receipt); !os.IsNotExist(err) {
		t.Fatalf("unapproved package produced a receipt: %v", err)
	}
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: prepared.RevisionID, Digest: prepared.Digest})
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = approval.ID

	started := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.cli.run", request)
	if started.ID == "" {
		t.Fatal("the approved package command did not return a run ID")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := api.NewClient(base, callerToken, nil)
	result := waitMCPRun(t, ctx, second, started.ID)
	if result.Status != "succeeded" || result.ExitCode == nil || *result.ExitCode != 0 ||
		!strings.Contains(result.Output, expected) {
		t.Fatalf("the package workflow did not return its imported step output after reconnect: %+v", result)
	}
	job, err := second.MonitorRunSummary(ctx, started.ID)
	if err != nil || job.ID != started.ID || job.Status != "success" || job.Target.Fingerprint != reviewed.Worker.Fingerprint {
		t.Fatalf("the approved package run did not use the shared exact worker monitor: %+v, %v", job, err)
	}
	if content, err := os.ReadFile(receipt); err != nil || string(content) != expected {
		t.Fatalf("the workflow did not use its bundled asset in the configured workspace: %q, %v", content, err)
	}
}

func writeMCPPackageWorkflowFile(t *testing.T, root, path, content string) {
	t.Helper()
	filename := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
