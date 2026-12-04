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

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTEnvironmentApplyWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-live-apply-caller-000000000000"
	const operatorToken = "fixture-live-apply-operator-0000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	workspace := t.TempDir()
	const source = "schema: dockpipe.environment/v1\nname: apply-fixture\nkind: container\nprovision:\n  workflow: harmless\n"
	const fixtureWorkflow = `name: harmless
imports: [provision.yml]
`
	const fixtureImport = `steps:
  - kind: host
    cmd: |
      test -n "$DOCKPIPE_ENVIRONMENT_INSTANCE_ID" || exit 1
      printf 'applied\n' >> "$DOCKPIPE_WORKDIR/provisioned"
`
	files := map[string]string{
		"dockpipe.config.json":             "{}",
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
	capabilities := writeRESTCapabilityConfig(t, `{"enable":["environments","environments.write","environments.apply"]}`)
	state := filepath.Join(t.TempDir(), "run-store")
	base, shutdown := runRESTFixtureCLI(t, ctx, executable, workspace, state, capabilities)
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	session := api.NewClient(base, callerToken, nil)

	ref := api.EnvironmentReference{Path: "environments.yaml"}
	saved, err := caller.SaveEnvironment(ctx, api.EnvironmentSave{Reference: ref, YAML: source})
	if err != nil {
		t.Fatal(err)
	}
	stale := approveEnvironmentFixture(t, ctx, caller, operator, ref, saved.SHA256, "stale")
	if _, err := caller.SaveEnvironment(ctx, api.EnvironmentSave{
		Reference: ref, Revision: saved.Revision, YAML: source + "# edit after approval\n",
	}); err != nil {
		t.Fatal(err)
	}
	staleRun, err := caller.ApplyEnvironment(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	staleResult := waitRESTRun(t, ctx, caller, staleRun.ID)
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
	changedSource := approveEnvironmentFixture(t, ctx, caller, operator, ref, current.SHA256, "source-changed")
	importPath := filepath.Join(workspace, "workflows", "harmless", "provision.yml")
	if err := os.WriteFile(importPath, []byte(fixtureImport+"# changed after approval\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	drifted, err := caller.ApplyEnvironment(ctx, changedSource)
	if err != nil {
		t.Fatal(err)
	}
	driftResult := waitRESTRun(t, ctx, caller, drifted.ID)
	if driftResult.Status != "failed" || !strings.Contains(driftResult.Output, "provisioning workflow changed after approval") {
		t.Fatalf("changed provisioning import reached execution: %+v", driftResult)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("changed provisioning import produced a marker: %v", err)
	}
	request := approveEnvironmentFixture(t, ctx, caller, operator, ref, current.SHA256, "current")
	missingApproval := request
	missingApproval.ApprovalID = ""
	_, err = caller.ApplyEnvironment(ctx, missingApproval)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	start, startErr := session.ApplyEnvironment(ctx, request)
	if startErr != nil {
		t.Fatal(startErr)
	}
	second := api.NewClient(base, callerToken, nil)

	retry, err := caller.ApplyEnvironment(ctx, request)
	if err != nil || retry.ID != start.ID {
		t.Fatalf("environment apply retry did not recover the same run: %+v, %v", retry, err)
	}
	finished := waitRESTRun(t, ctx, caller, start.ID)
	if finished.Status != "succeeded" || finished.ExitCode == nil || *finished.ExitCode != 0 {
		t.Fatalf("reviewed environment apply failed: %+v", finished)
	}
	result, resultErr := second.Get(ctx, start.ID)
	if resultErr != nil {
		t.Fatal(resultErr)
	}
	if result.ID != finished.ID || result.Status != "succeeded" {
		t.Fatalf("second REST client could not read the result: %+v", result)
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
	restarted, _ := runRESTFixtureCLI(t, ctx, executable, workspace, state, capabilities)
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

func approveEnvironmentFixture(t *testing.T, ctx context.Context, caller, operator *api.Client, ref api.EnvironmentReference, digest, key string) api.StartRequest {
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
