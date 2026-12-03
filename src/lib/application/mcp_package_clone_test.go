//go:build linux || darwin || windows

package application

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPackageCloneUsesReviewedArchive(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-package-clone-caller-0000000000"
	const operatorToken = "fixture-package-clone-operator-00000000"
	global := t.TempDir()
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()

	source := t.TempDir()
	writeMCPPackageWorkflowFile(t, source, "package.yml", "kind: workflow\nname: fixture\nversion: 1.0.0\nallow_clone: true\n")
	writeMCPPackageWorkflowFile(t, source, "config.yml", "name: fixture\nsteps: [{kind: host, cmd: 'echo unused'}]\n")
	writeMCPPackageWorkflowFile(t, source, "assets/notes.txt", "first authored version\n")
	archive := writeReviewedWorkflowArchive(t, global, source, "fixture")
	workspace := t.TempDir()
	writeMCPPackageWorkflowFile(t, workspace, "capabilities.json", `{"enable":["packages.clone"]}`)
	base, _ := runMCPFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"))
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()

	selection := api.PackageCloneRequest{Archive: archive.Archive, Entry: "workflows/fixture/config.yml", ArchiveSHA256: archive.SHA256, Name: "my-workflow"}
	invalid := selection
	invalid.Name = "../outside"
	_, err := caller.PreparePackageClone(ctx, invalid)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	review := callWorkflowMCP[struct{ Result api.Validation }](t, ctx, first, "dockpipe.package.prepare_clone", selection).Result
	rest, err := caller.PreparePackageClone(ctx, selection)
	if err != nil || review.RevisionID == "" || review.RevisionID != rest.RevisionID {
		t.Fatalf("MCP and REST did not prepare the same clone: %+v / %+v, %v", review, rest, err)
	}
	details, err := operator.Revision(ctx, review.RevisionID)
	if err != nil || details.Command == nil || !strings.Contains(strings.Join(details.Command.Arguments, " "), archive.SHA256) ||
		details.Worker.Fingerprint == "" {
		t.Fatalf("approval did not bind exact clone bytes and worker: %+v, %v", details, err)
	}

	startRequest := func(review api.Validation, key string) api.StartRequest {
		t.Helper()
		approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
		if err != nil {
			t.Fatal(err)
		}
		return api.StartRequest{RevisionID: review.RevisionID, ApprovalID: approval.ID, Target: "local", IdempotencyKey: key}
	}
	_, err = caller.Start(ctx, api.StartRequest{RevisionID: review.RevisionID, Target: "local", IdempotencyKey: "unapproved"})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	stale := startRequest(review, "stale-clone")
	writeMCPPackageWorkflowFile(t, source, "assets/notes.txt", "second authored version\n")
	replacement := writeReviewedWorkflowArchive(t, global, source, "fixture")
	_, err = caller.PreparePackageClone(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	oldRun, err := caller.Start(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if result := waitMCPRun(t, ctx, caller, oldRun.ID); result.Status != "failed" || !strings.Contains(result.Output, "archive changed since review") {
		t.Fatalf("clone did not reject stale archive bytes: %+v", result)
	}
	destination := filepath.Join(workspace, "workflows", selection.Name)
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("stale clone published a destination: %v", err)
	}

	selection.ArchiveSHA256 = replacement.SHA256
	review, err = caller.PreparePackageClone(ctx, selection)
	if err != nil || review.RevisionID == "" {
		t.Fatalf("prepare the current clone: %+v, %v", review, err)
	}
	run := callWorkflowMCP[api.Run](t, ctx, first, "dockpipe.workflow.run", startRequest(review, "clone-current"))
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := api.NewClient(base, callerToken, nil)
	if result := waitMCPRun(t, ctx, second, run.ID); result.Status != "succeeded" || !strings.Contains(result.Output, "workflows/my-workflow") {
		t.Fatalf("reviewed clone was unavailable after reconnect: %+v", result)
	}
	job, err := second.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.ID != run.ID || job.Target.Fingerprint != details.Worker.Fingerprint {
		t.Fatalf("clone bypassed the embedded task monitor: %+v, %v", job, err)
	}

	native := t.TempDir()
	command := exec.CommandContext(ctx, executable, "clone", "fixture", "--workdir", native, "--to", filepath.Join(native, "copy"))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("native clone failed: %v, %s", err, output)
	}
	for _, name := range []string{"package.yml", "config.yml", "assets/notes.txt"} {
		expected, nativeErr := os.ReadFile(filepath.Join(native, "copy", name))
		actual, cloneErr := os.ReadFile(filepath.Join(destination, name))
		if nativeErr != nil || cloneErr != nil || !bytes.Equal(expected, actual) {
			t.Fatalf("reviewed clone differed from native clone for %s: %v / %v", name, nativeErr, cloneErr)
		}
	}
	selection.Name = "existing"
	review, err = second.PreparePackageClone(ctx, selection)
	if err != nil || review.RevisionID == "" {
		t.Fatalf("prepare the conflicting clone: %+v, %v", review, err)
	}
	writeMCPPackageWorkflowFile(t, workspace, "workflows/existing/config.yml", "keep this file")
	blocked, err := second.Start(ctx, startRequest(review, "clone-existing"))
	if err != nil {
		t.Fatal(err)
	}
	if result := waitMCPRun(t, ctx, second, blocked.ID); result.Status != "failed" || !strings.Contains(result.Output, "destination exists") {
		t.Fatalf("clone failed to protect an existing destination: %+v", result)
	}
	if kept, err := os.ReadFile(filepath.Join(workspace, "workflows/existing/config.yml")); err != nil || string(kept) != "keep this file" {
		t.Fatalf("clone changed the existing directory: %q, %v", kept, err)
	}

	writeMCPPackageWorkflowFile(t, source, "package.yml", "kind: workflow\nname: fixture\nversion: 1.0.0\nallow_clone: false\n")
	denied := writeReviewedWorkflowArchive(t, global, source, "fixture")
	selection.ArchiveSHA256 = denied.SHA256
	_, err = second.PreparePackageClone(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	writeMCPPackageWorkflowFile(t, source, "package.yml", "kind: workflow\nname: fixture\nversion: 1.0.0\nallow_clone: true\n")
	writeMCPPackageWorkflowFile(t, source, "config.yml", "steps: [")
	editable := writeReviewedWorkflowArchive(t, global, source, "fixture")
	selection.ArchiveSHA256, selection.Name = editable.SHA256, "repair-workflow"
	review, err = second.PreparePackageClone(ctx, selection)
	if err != nil || review.RevisionID == "" {
		t.Fatalf("a cloneable workflow could not be prepared for source repair: %+v, %v", review, err)
	}
}
