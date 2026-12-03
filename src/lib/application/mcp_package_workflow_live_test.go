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
	buildArchive := func() string {
		t.Helper()
		digest, err := packagebuild.WriteDirTarGzWithPrefix(source, archive, "workflows/fixture")
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	digest := buildArchive()
	writeMCPPackageWorkflowFile(t, workspace, "capabilities.json", `{"enable":["packages.read","workflows.run"]}`)
	writeMCPPackageWorkflowFile(t, workspace, "dockpipe.config.json", "{}")
	writeMCPPackageWorkflowFile(t, workspace, "workflows/fixture/config.yml",
		"steps: [{kind: host, cmd: 'echo the project copy did not come from the package'}]\n")

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"))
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
	const entry = "workflows/fixture/config.yml"
	selection := api.PackageWorkflowRunRequest{Archive: selected.Path, Entry: entry, ArchiveSHA256: digest}
	prepared := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.workflow.package.prepare_run", selection).Result
	sdkPrepared, err := caller.PreparePackageWorkflow(ctx, selection)
	if err != nil || prepared.RevisionID == "" || sdkPrepared.RevisionID != prepared.RevisionID || sdkPrepared.Digest != prepared.Digest {
		t.Fatalf("MCP and REST prepared different package commands: %+v / %+v, %v", prepared, sdkPrepared, err)
	}
	_, err = caller.PrepareCommand(ctx, api.CommandRequest{Arguments: []string{"get", "workdir"}})
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
	reviewed, err := operator.Revision(ctx, prepared.RevisionID)
	arguments := []string{"workflow", "run-package-reviewed", "--archive", archive, "--entry", entry,
		"--workdir", workspace, "--expected-sha256", digest}
	if err != nil || reviewed.Command == nil || !slices.Equal(reviewed.Command.Arguments, arguments) || reviewed.Worker.Fingerprint == "" {
		t.Fatalf("operator review omitted the installed archive digest, entry or exact worker: %+v, %v", reviewed, err)
	}

	startRequest := func(review api.Validation, key string) api.StartRequest {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return api.StartRequest{RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: key}
	}
	_, err = caller.Start(ctx, api.StartRequest{RevisionID: prepared.RevisionID, Target: "local", IdempotencyKey: "unapproved"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	stale := startRequest(prepared, "stale-archive")
	const replacement = "content from the replacement archive\n"
	writeMCPPackageWorkflowFile(t, source, "assets/message.txt", replacement)
	replacementDigest := buildArchive()
	if replacementDigest == digest {
		t.Fatal("the replacement did not change the archive digest")
	}

	_, err = caller.PreparePackageWorkflow(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	rejected, err := caller.Start(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if result := waitMCPRun(t, ctx, caller, rejected.ID); result.Status != "failed" ||
		!strings.Contains(result.Output, infrastructure.ErrReviewedPackageChanged.Error()) {
		t.Fatalf("approved run did not reject changed archive bytes: %+v", result)
	}
	receipt := filepath.Join(workspace, "receipt.txt")
	if _, err := os.Stat(receipt); !os.IsNotExist(err) {
		t.Fatalf("unapproved archive content produced a receipt: %v", err)
	}

	cached, err := infrastructure.WorkflowConfigOnDiskPath(workspace, infrastructure.FormatTarWorkflowURI(archive, entry))
	if err != nil {
		t.Fatal(err)
	}
	writeMCPPackageWorkflowFile(t, filepath.Dir(cached), "assets/message.txt", "content from a modified cache")
	selection.ArchiveSHA256 = replacementDigest
	replacementReview, err := caller.PreparePackageWorkflow(ctx, selection)
	if err != nil || replacementReview.RevisionID == "" || replacementReview.RevisionID == prepared.RevisionID {
		t.Fatalf("new archive bytes did not get a new revision: %+v, %v", replacementReview, err)
	}

	request := startRequest(replacementReview, "installed-package")
	started := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", request)
	if started.ID == "" {
		t.Fatal("the approved package command did not return a run ID")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := api.NewClient(base, callerToken, nil)
	result := waitMCPRun(t, ctx, second, started.ID)
	if result.Status != "succeeded" || result.ExitCode == nil || *result.ExitCode != 0 ||
		!strings.Contains(result.Output, replacement) {
		t.Fatalf("the package workflow did not return its imported step output after reconnect: %+v", result)
	}
	job, err := second.MonitorRunSummary(ctx, started.ID)
	if err != nil || job.ID != started.ID || job.Status != "success" || job.Target.Fingerprint != reviewed.Worker.Fingerprint {
		t.Fatalf("the approved package run did not use the shared exact worker monitor: %+v, %v", job, err)
	}
	if content, err := os.ReadFile(receipt); err != nil || string(content) != replacement {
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
