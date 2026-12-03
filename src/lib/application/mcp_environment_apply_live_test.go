//go:build linux

package application

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPEnvironmentApplyWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-live-apply-caller-000000000000"
	const operatorToken = "fixture-live-apply-operator-0000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	workspace := t.TempDir()
	const source = "schema: dockpipe.environment/v1\nname: apply-fixture\nkind: container\nprovision:\n  workflow: harmless\n"
	const fixtureWorkflow = `name: harmless
imports: [provision.yml]
`
	const fixtureImport = `steps:
  - kind: host
    cmd: |
      test -n "$DOCKPIPE_ENVIRONMENT_INSTANCE_ID"
      printf 'applied\n' >> "$DOCKPIPE_WORKDIR/provisioned"
`
	files := map[string]string{
		"dockpipe.config.json":             "{}",
		"capabilities.json":                `{"enable":["environments","environments.write","environments.apply"]}`,
		"workflows/harmless/config.yml":    fixtureWorkflow,
		"workflows/harmless/provision.yml": fixtureImport,
	}
	for name, content := range files {
		path := filepath.Join(workspace, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
	defer cancel()
	state := filepath.Join(t.TempDir(), "run-store")
	base, shutdown := runMCPFixtureCLI(t, ctx, executable, workspace, state)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := connectWorkflowMCP(t, ctx, base, callerToken)
	defer session.Close()

	ref := api.EnvironmentReference{Path: "environments.yaml"}
	saved, err := caller.SaveEnvironment(ctx, api.EnvironmentSave{Reference: ref, YAML: source})
	if err != nil {
		t.Fatal(err)
	}
	stale := approveMCPEnvironmentFixture(t, ctx, caller, operator, ref, saved.SHA256, "stale")
	if _, err := caller.SaveEnvironment(ctx, api.EnvironmentSave{
		Reference: ref, Revision: saved.Revision, YAML: source + "# edit after approval\n",
	}); err != nil {
		t.Fatal(err)
	}
	staleRun, err := caller.ApplyEnvironment(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	staleResult := waitMCPRun(t, ctx, caller, staleRun.ID)
	if staleResult.Status != "failed" || !strings.Contains(staleResult.Output, "definition changed after approval") {
		t.Fatalf("stale review reached provisioning: %+v", staleResult)
	}
	marker := filepath.Join(workspace, "provisioned")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("stale review produced a marker: %v", err)
	}

	current, err := caller.EnvironmentShow(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	changedSource := approveMCPEnvironmentFixture(t, ctx, caller, operator, ref, current.SHA256, "source-changed")
	importPath := filepath.Join(workspace, "workflows", "harmless", "provision.yml")
	if err := os.WriteFile(importPath, []byte(fixtureImport+"# changed after approval\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	drifted, err := caller.ApplyEnvironment(ctx, changedSource)
	if err != nil {
		t.Fatal(err)
	}
	driftResult := waitMCPRun(t, ctx, caller, drifted.ID)
	if driftResult.Status != "failed" || !strings.Contains(driftResult.Output, "provisioning workflow changed after approval") {
		t.Fatalf("changed provisioning import reached execution: %+v", driftResult)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("changed provisioning import produced a marker: %v", err)
	}
	request := approveMCPEnvironmentFixture(t, ctx, caller, operator, ref, current.SHA256, "current")
	missingApproval := request
	missingApproval.ApprovalID = ""
	_, err = caller.ApplyEnvironment(ctx, missingApproval)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	start := callWorkflowMCP[api.Run](t, ctx, session, "dockpipe.environment.apply", request)
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()

	retry, err := caller.ApplyEnvironment(ctx, request)
	if err != nil || retry.ID != start.ID {
		t.Fatalf("environment apply retry did not recover the same run: %+v, %v", retry, err)
	}
	finished := waitMCPRun(t, ctx, caller, start.ID)
	if finished.Status != "succeeded" || finished.ExitCode == nil || *finished.ExitCode != 0 {
		t.Fatalf("reviewed environment apply failed: %+v", finished)
	}
	result := callWorkflowMCP[api.Run](t, ctx, second, "dockpipe.run.get", api.RunRequest{RunID: start.ID})
	if result.ID != finished.ID || result.Status != "succeeded" {
		t.Fatalf("second MCP client could not read the result: %+v", result)
	}
	job, err := caller.MonitorRun(ctx, start.ID)
	if err != nil || job.ID != start.ID || job.Status != "success" || job.Target.Fingerprint == "" {
		t.Fatalf("environment apply did not use the broker monitor: %+v, %v", job, err)
	}
	content, err := os.ReadFile(marker)
	if err != nil || string(content) != "applied\n" {
		t.Fatalf("provisioning marker was missing or duplicated: %q, %v", content, err)
	}
	observed, err := caller.EnvironmentStatus(ctx, ref)
	if err != nil || observed.InstanceID == "" {
		t.Fatalf("environment instance did not get a stable identity: %+v, %v", observed, err)
	}
	shutdown()
	restarted, _ := runMCPFixtureCLI(t, ctx, executable, workspace, state)
	restored := api.NewClient(restarted, callerToken, nil)
	retry, err = restored.ApplyEnvironment(ctx, request)
	if err != nil || retry.ID != finished.ID || retry.Status != finished.Status {
		t.Fatalf("restart did not recover the same environment apply: %+v, %v", retry, err)
	}
	content, err = os.ReadFile(marker)
	if err != nil || string(content) != "applied\n" {
		t.Fatalf("restart replayed the provisioning workflow: %q, %v", content, err)
	}
}

func approveMCPEnvironmentFixture(t *testing.T, ctx context.Context, caller, operator *api.Client, ref api.EnvironmentReference, digest, key string) api.StartRequest {
	t.Helper()
	review, err := caller.PrepareEnvironmentApply(ctx, api.EnvironmentApply{Reference: ref, SHA256: digest})
	if err != nil || review.RevisionID == "" {
		t.Fatalf("environment review: %+v, %v", review, err)
	}
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: review.RevisionID, Digest: review.Digest})
	if err != nil {
		t.Fatal(err)
	}
	return api.StartRequest{RevisionID: review.RevisionID, Target: "local", ApprovalID: approval.ID, IdempotencyKey: key}
}

func runMCPFixtureCLI(t *testing.T, parent context.Context, executable, workspace, state string, options ...string) (string, func()) {
	t.Helper()
	ctx, stop := context.WithCancel(parent)
	args := []string{"mcp", "serve", "--workdir", workspace,
		"--allow-submitted-workflows", "--run-store", state, "--capabilities-file", filepath.Join(workspace, "capabilities.json")}
	command := exec.CommandContext(ctx, executable, append(args, options...)...)
	command.Dir = workspace
	command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	command.WaitDelay = 2 * time.Second
	command.Stderr = os.Stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		stop()
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	shutdown := sync.OnceFunc(func() {
		stop()
		_ = command.Wait()
	})
	t.Cleanup(shutdown)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "http://127.0.0.1:") {
		t.Fatalf("could not read the CLI MCP listener address: %q, %v", line, err)
	}
	return strings.TrimSpace(line), shutdown
}
