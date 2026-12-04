//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/workspacegit"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTPairedGitConflictResolution(t *testing.T) {
	clearRESTGitConfigOverrides(t)
	const token = "fixture-git-conflict-caller-0000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-git-conflict-operator-00000000")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()

	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.CommandContext(ctx, "git", args...)
		command.Dir = repo
		command.Env = workspaceGitEnvironment()
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	commit := func(path, contents, subject string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, path), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "--", path)
		git("commit", "-m", subject)
		return git("rev-parse", "HEAD")
	}
	git("init", "--initial-branch=main", "--template=")
	git("config", "user.name", "DockPipe Git Fixture")
	git("config", "user.email", "fixture@example.invalid")
	git("config", "commit.gpgsign", "false")
	git("config", "core.hooksPath", "/dev/null")
	git("config", "core.excludesFile", "/dev/null")
	const path = "conflict.txt"
	commit(path, "base\n", "Base")
	git("switch", "-c", "source")
	conflictCommit := commit(path, "source value\n", "First selected commit")
	followingCommit := commit("following.txt", "following value\n", "Second selected commit")
	git("switch", "main")
	initialHead := commit(path, "destination value\n", "Destination change")

	root := contract.FeatureRoot{
		ID: "project", Name: "Project", GitRead: true, GitWrite: true, FilesRead: true, FilesWrite: true,
	}
	workerRoot := filepath.Join(t.TempDir(), "worker")
	permissions := remote.FeaturePermissions{
		Schema: contract.FeatureVersion,
		Roots:  []remote.FeatureRootPermission{{FeatureRoot: root, Path: repo}},
		// This fixture can run on hosts without a delegated cgroup.
		ProcessRecovery: "host-reboot",
	}
	if err := remote.SaveFeaturePermissions(workerRoot, permissions); err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{
		{Feature: "git.read", Roots: []string{root.ID}}, {Feature: "git.write", Roots: []string{root.ID}},
		{Feature: "files.read", Roots: []string{root.ID}}, {Feature: "files.write", Roots: []string{root.ID}},
	}
	scopedState := startPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
	workspace := t.TempDir()
	config, err := json.Marshal(workflowCapabilityConfig{Enable: []string{"remote"}, ScopedState: scopedState})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", configPath)
	client := api.NewClient(endpoint, token, nil)
	discovery := api.NewClient(endpoint, token, nil)
	catalog := waitRESTConflictCatalog(t, ctx, discovery)
	target := catalog.Target

	prepare := func(request api.GitRequest) contract.FeatureRequest {
		t.Helper()
		operation, err := client.PrepareRemoteGit(ctx, api.RemoteGitRequest{Target: target, Root: root.ID, Request: request})
		if err != nil || operation.Target != target || operation.Root != root.ID || operation.Action != "git."+request.Action {
			t.Fatalf("prepare exact paired %s: %+v, %v", request.Action, operation, err)
		}
		return operation
	}
	run := func(request api.GitRequest) api.GitSnapshot {
		t.Helper()
		operation := prepare(request)
		if _, err := client.SubmitRemoteFeature(ctx, operation); err != nil {
			t.Fatal(err)
		}
		return decodeGitConflictSnapshot(t, awaitRESTGitConflictOperation(t, ctx, client, operation))
	}

	before := run(api.GitRequest{Action: "status"})
	if before.Head != initialHead || before.Operation != nil {
		t.Fatalf("unexpected starting paired Git state: %+v", before)
	}
	selection := []string{conflictCommit, followingCommit}
	start := api.RemoteGitRequest{Target: target, Root: root.ID, Request: api.GitRequest{
		Action: "cherry-pick", Snapshot: before.Snapshot, Commits: selection, Confirm: true,
	}}
	_, err = client.PrepareRemoteGit(ctx, api.RemoteGitRequest{Target: target, Root: "ungranted", Request: start.Request})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	prepared := callWorkflowCapability[contract.FeatureRequest](t, ctx, discovery, "dockpipe.git.remote.prepare", start)
	submitted := callWorkflowCapability[contract.FeatureOperation](t, ctx, discovery, "dockpipe.remote.submit", prepared)
	if submitted.Request.ID != prepared.ID || submitted.Request.Target != target {
		t.Fatalf("REST submitted a different remote intent: %+v", submitted)
	}

	client = api.NewClient(endpoint, token, nil)
	stopped := decodeGitConflictSnapshot(t, awaitRESTGitConflictOperation(t, ctx, client, prepared))
	if stopped.Operation == nil || stopped.Operation.Kind != "cherry-pick" ||
		stopped.Operation.Current != conflictCommit || !slices.Equal(stopped.Operation.Remaining, selection) ||
		!slices.Equal(stopped.Operation.Conflicts, []string{path}) || stopped.Operation.CanContinue {
		t.Fatalf("reconnected client did not find the stopped native queue: %+v", stopped.Operation)
	}
	review := run(api.GitRequest{Action: "compare", Comparison: "combined", Paths: []string{path}, Snapshot: stopped.Snapshot})
	if review.Review == nil || !review.Review.Conflict || review.Review.Path != path || review.Review.Patch != "" {
		t.Fatalf("paired comparison lost the unmerged-file marker: %+v", review.Review)
	}

	file := func(request api.FileRequest) api.FileResult {
		t.Helper()
		prepared, err := client.PrepareRemoteFile(ctx, api.RemoteFileRequest{Target: target, Root: root.ID, Request: request})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.SubmitRemoteFeature(ctx, prepared); err != nil {
			t.Fatal(err)
		}
		return awaitRESTFileOperation(t, ctx, client, prepared)
	}
	conflicted := file(api.FileRequest{Action: "read", Path: path})
	if !strings.Contains(string(conflicted.Content), "source value") ||
		!strings.Contains(string(conflicted.Content), "destination value") || conflicted.Revision == "" {
		t.Fatalf("the paired file read omitted the reviewed conflict contents: %+v", conflicted)
	}
	const resolution = "reviewed resolution\n"
	saved := file(api.FileRequest{Action: "write", Path: path, Revision: conflicted.Revision, Content: []byte(resolution)})
	if saved.Revision == conflicted.Revision {
		t.Fatal("saving the resolution did not advance its file revision")
	}

	stale := prepare(api.GitRequest{Action: "resolve-stage", Snapshot: stopped.Snapshot, Paths: []string{path}, Confirm: true})
	if _, err := client.SubmitRemoteFeature(ctx, stale); err != nil {
		t.Fatal(err)
	}
	staleResult := awaitRESTGitConflictOperation(t, ctx, client, stale)
	if staleResult.Status != "failure" || staleResult.Result.Error != workspacegit.ErrSnapshotChanged.Error() {
		t.Fatalf("stale paired Git review returned %s: %s", staleResult.Status, staleResult.Result.Error)
	}
	refreshed := run(api.GitRequest{Action: "status"})
	if refreshed.Snapshot == stopped.Snapshot || refreshed.Operation == nil ||
		!slices.Equal(refreshed.Operation.Conflicts, []string{path}) {
		t.Fatalf("stale resolution changed the native queue: %+v", refreshed)
	}
	staged := run(api.GitRequest{Action: "resolve-stage", Snapshot: refreshed.Snapshot, Paths: []string{path}, Confirm: true})
	if staged.Operation == nil || !staged.Operation.CanContinue || len(staged.Operation.Conflicts) != 0 {
		t.Fatalf("worker did not stage the reviewed resolution: %+v", staged.Operation)
	}
	completed := run(api.GitRequest{Action: "operation-continue", Snapshot: staged.Snapshot})
	if completed.Operation != nil || completed.Head == initialHead || len(completed.Changes) != 0 {
		t.Fatalf("worker did not complete the remaining Git queue: %+v", completed)
	}
	if actual := git("show", "HEAD:"+path); actual != strings.TrimSpace(resolution) {
		t.Fatalf("native Git recorded the wrong resolution: %q", actual)
	}
	if actual := git("show", "HEAD:following.txt"); actual != "following value" {
		t.Fatalf("native Git did not apply the second selected commit: %q", actual)
	}
	if actual := git("log", "-2", "--format=%s"); actual != "Second selected commit\nFirst selected commit" {
		t.Fatalf("native Git did not respect the reviewed commit order: %q", actual)
	}
}

func waitRESTConflictCatalog(t *testing.T, ctx context.Context, session *api.Client) contract.FeatureCatalog {
	t.Helper()
	for {
		catalog := callWorkflowCapability[[]contract.FeatureCatalog](t, ctx, session, "dockpipe.remote.catalog", struct{}{})
		if len(catalog) == 1 && len(catalog[0].Roots) == 1 {
			return catalog[0]
		}
		waitForRESTFixture(t, ctx)
	}
}

func awaitRESTGitConflictOperation(t *testing.T, ctx context.Context, client *api.Client, request contract.FeatureRequest) contract.FeatureOperation {
	t.Helper()
	for {
		operation, err := client.RemoteFeatureStatus(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		if operation.Result != nil {
			if operation.Request.ID != request.ID || operation.Request.Target != request.Target {
				t.Fatalf("the broker returned a result from another intent: %+v", operation)
			}
			return operation
		}
		waitForRESTFixture(t, ctx)
	}
}

func decodeGitConflictSnapshot(t *testing.T, operation contract.FeatureOperation) api.GitSnapshot {
	t.Helper()
	var snapshot api.GitSnapshot
	if operation.Result == nil {
		t.Fatalf("paired Git %s (%s) returned %s without a result", operation.Request.Action, operation.Request.ID, operation.Status)
	}
	if operation.Status != "success" {
		t.Fatalf("paired Git %s (%s) returned %s: %s", operation.Request.Action, operation.Request.ID, operation.Status, operation.Result.Error)
	}
	if err := json.Unmarshal(operation.Result.Payload, &snapshot); err != nil {
		t.Fatalf("decode paired Git %s (%s) result: %v", operation.Request.Action, operation.Request.ID, err)
	}
	return snapshot
}
