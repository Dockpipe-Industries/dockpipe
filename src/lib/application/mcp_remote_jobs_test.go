//go:build linux

package application

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPPairedCLIJobs(t *testing.T) {
	const callerToken = "fixture-paired-cli-caller-000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-paired-cli-operator-00000000000")
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()

	workspace := t.TempDir()
	requestedPath := filepath.Join(workspace, "path with spaces; literal")
	if err := os.Mkdir(requestedPath, 0o700); err != nil {
		t.Fatal(err)
	}
	holdWorkflow := filepath.Join(workspace, "hold.yml")
	if err := os.WriteFile(holdWorkflow, []byte("name: cli-job\nsteps:\n  - kind: host\n    cmd: |\n      printf 'paired-cli-started\\n'\n      sleep 20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := contract.Profile{Workdir: workspace, TimeoutSeconds: 30, CLIArguments: []string{"get", "workdir", "--workdir", requestedPath}}
	worker := contract.WorkerConfig{Profiles: map[string]contract.Profile{
		"workspace": profile,
		"private":   profile,
		"hold":      {Workdir: workspace, TimeoutSeconds: 30, CLIArguments: []string{"--workdir", workspace, "--workflow-file", holdWorkflow}},
	}}
	grants := []contract.AccessGrant{{Feature: "workflows.run", Profiles: []string{"workspace", "hold"}}}
	state := startMCPPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), pairedCLIWorkerExecutable(t), worker, grants)
	capabilities := filepath.Join(workspace, "capabilities.json")
	if err := os.WriteFile(capabilities, []byte(`{"enable":["remote"],"scoped_remote_state":"`+state+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	caller := api.NewClient(base, callerToken, nil)
	var catalogs []contract.FeatureCatalog
	for ctx.Err() == nil {
		var err error
		catalogs, err = caller.RemoteWorkflowCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) != 0 {
			break
		}
		waitForMCPFixture(t, ctx)
	}
	if len(catalogs) != 1 || !slices.Equal(catalogs[0].WorkflowProfiles, []string{"hold", "workspace"}) {
		t.Fatalf("catalog did not project the granted profiles: %+v", catalogs)
	}
	target := catalogs[0].Target
	request := contract.Submission{ID: "private-job", Node: target.Node, Target: target, Profile: "private"}
	_, err := caller.StartRemoteWorkflow(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	first := connectWorkflowMCP(t, ctx, base, callerToken)
	defer first.Close()
	request.ID, request.Profile = "paired-cli-argv", "workspace"
	started := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, first, "dockpipe.remote.workflow.start", request).Result
	if started.Submission != request || started.RequestedBy == "" {
		t.Fatalf("unexpected broker admission: %+v", started)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second := connectWorkflowMCP(t, ctx, base, callerToken)
	defer second.Close()
	retry, err := caller.StartRemoteWorkflow(ctx, request)
	if err != nil || retry.Submission != request || !retry.CreatedAt.Equal(started.CreatedAt) {
		t.Fatalf("retry did not preserve the exact job: %+v, %v", retry, err)
	}
	ref := api.RemoteJobReference{ID: request.ID}
	for {
		job := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, second, "dockpipe.remote.workflow.status", ref).Result
		if job.Resolved() {
			if job.Status != "success" || job.Result == nil || !strings.Contains(job.Result.Log, requestedPath+"\n") {
				t.Fatalf("paired CLI did not preserve the exact path argument: %+v", job.Result)
			}
			break
		}
		waitForMCPFixture(t, ctx)
	}
	jobs, err := caller.RemoteWorkflowJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].ID != request.ID || jobs[0].Result != nil {
		t.Fatalf("unexpected scoped broker jobs: %+v, %v", jobs, err)
	}

	request.ID, request.Profile = "paired-cli-cancel", "hold"
	if _, err := caller.StartRemoteWorkflow(ctx, request); err != nil {
		t.Fatal(err)
	}
	ref.ID = request.ID
	for {
		preview := callWorkflowMCP[struct{ Result contract.LiveLogView }](t, ctx, second, "dockpipe.remote.workflow.log", ref).Result
		if preview.Status == "running" && bytes.Contains(preview.Log.Data, []byte("paired-cli-started\n")) {
			break
		}
		if preview.Status == "failure" {
			job, err := caller.RemoteWorkflowStatus(ctx, ref)
			t.Fatalf("paired CLI job failed before publishing live output: %+v, %v", job.Result, err)
		}
		waitForMCPFixture(t, ctx)
	}
	if job, err := caller.CancelRemoteWorkflow(ctx, ref); err != nil || !job.CancelRequested {
		t.Fatalf("paired CLI cancellation was not accepted: %+v, %v", job, err)
	}
	for {
		job, err := caller.RemoteWorkflowStatus(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if job.Resolved() {
			if job.Status != "cancelled" {
				t.Fatalf("unexpected terminal job status: %+v", job)
			}
			break
		}
		waitForMCPFixture(t, ctx)
	}
}

func waitForMCPFixture(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(80 * time.Millisecond):
	}
}

func pairedCLIWorkerExecutable(t *testing.T) string {
	t.Helper()
	testExecutable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dockpipe-test-cli")
	quoted := "'" + strings.ReplaceAll(testExecutable, "'", "'\\''") + "'"
	entry := "#!/bin/sh\nexec " + quoted + " -test.run '^TestMCPPairedCLIWorkerProcess$' -- dockpipe-paired-cli-fixture \"$@\"\n"
	if err := os.WriteFile(path, []byte(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMCPPairedCLIWorkerProcess(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index < 0 || index+1 >= len(os.Args) || os.Args[index+1] != "dockpipe-paired-cli-fixture" {
		return
	}
	if err := Run(os.Args[index+2:], nil); err != nil {
		t.Fatal(err)
	}
}
