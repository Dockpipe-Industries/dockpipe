//go:build linux

package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/workspacegit"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTWorkspaceGitPermissions(t *testing.T) {
	clearRESTGitConfigOverrides(t)
	const callerToken = "fixture-workspace-git-caller-0000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-workspace-git-operator-000000000")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	root := t.TempDir()
	origin := t.TempDir()
	git := func(directory string, arguments ...string) string {
		t.Helper()
		command := exec.CommandContext(ctx, "git", append([]string{"-C", directory}, arguments...)...)
		command.Env = workspaceGitEnvironment()
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", arguments, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git(root, "init", "--initial-branch=main", "--template=")
	git(root, "config", "user.name", "DockPipe Git Fixture")
	git(root, "config", "user.email", "fixture@example.invalid")
	git(root, "config", "commit.gpgsign", "false")
	git(root, "config", "core.excludesFile", "/dev/null")
	hooks := filepath.Join(root, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	git(root, "config", "core.hooksPath", hooks)
	git(origin, "init", "--bare", "--template=")
	git(origin, "config", "core.hooksPath", "/dev/null")
	git(root, "remote", "add", "origin", origin)
	file := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(file, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(root, "add", "sample.txt")
	git(root, "commit", "-m", "Initial fixture")

	hook := "#!/bin/sh\n[ -z \"$DOCKPIPE_API_TOKEN$DOCKPIPE_API_OPERATOR_TOKEN\" ] || exit 1\nprintf verified > .git/git-hook-fixture\n"
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte(hook), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("reviewed change\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workerRoot := filepath.Join(t.TempDir(), "paired-worker")
	permissions := remote.FeaturePermissions{Schema: contract.FeatureVersion, Roots: []remote.FeatureRootPermission{
		{FeatureRoot: contract.FeatureRoot{ID: "project", Name: "Project", GitRead: true, GitWrite: true, GitPublish: true}, Path: root},
	}}
	if err := remote.SaveFeaturePermissions(workerRoot, permissions); err != nil {
		t.Fatal(err)
	}
	state := startPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, []contract.AccessGrant{{Feature: "git.read", Roots: []string{"project"}}})
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	config, err := json.Marshal(map[string]any{"enable": []string{"git.read", "git.write", "git.publish", "remote"}, "scoped_remote_state": state})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capabilities, config, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", root, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	caller := api.NewClient(base, callerToken, nil)
	first := api.NewClient(base, callerToken, nil)

	read, err := caller.GitRead(ctx, api.GitRequest{Action: "status"})
	if err != nil || len(read.Changes) != 1 || read.Changes[0].Path != "sample.txt" {
		t.Fatalf("unexpected local review: %+v, %v", read, err)
	}
	_, err = caller.GitRead(ctx, api.GitRequest{Action: "stage", Snapshot: read.Snapshot, Paths: []string{"sample.txt"}})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	staged := callWorkflowCapability[api.GitSnapshot](t, ctx, first, "dockpipe.git.write", api.GitRequest{
		Action: "stage", Snapshot: read.Snapshot, Paths: []string{"sample.txt"},
	})
	_, err = caller.GitWrite(ctx, api.GitRequest{Action: "commit-index", Snapshot: read.Snapshot, Message: "Stale commit", Confirm: true})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	var stale *api.APIError
	if !errors.As(err, &stale) || stale.Message != workspacegit.ErrSnapshotChanged.Error() {
		t.Fatalf("stale Git review did not explain how to recover: %v", err)
	}
	_, err = caller.GitWrite(ctx, api.GitRequest{Action: "commit-index", Snapshot: staged.Snapshot, Message: "No confirmation"})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	committed, err := caller.GitWrite(ctx, api.GitRequest{Action: "commit-index", Snapshot: staged.Snapshot, Message: "Reviewed change", Confirm: true})
	if err != nil || committed.Head == read.Head || len(committed.Changes) != 0 {
		t.Fatalf("reviewed Git commit did not complete: %+v, %v", committed, err)
	}
	if proof, err := os.ReadFile(filepath.Join(root, ".git", "git-hook-fixture")); err != nil || string(proof) != "verified" {
		t.Fatalf("Git hook did not verify its child environment: %q, %v", proof, err)
	}
	_, err = caller.GitWrite(ctx, api.GitRequest{Action: "push", Snapshot: committed.Snapshot})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	if published := git(origin, "for-each-ref", "--format=%(objectname)", "refs/heads/main"); published != "" {
		t.Fatalf("forbidden Git write created the origin branch at %s", published)
	}

	if _, err := caller.GitPublish(ctx, api.GitRequest{Action: "push", Snapshot: committed.Snapshot}); err != nil {
		t.Fatal(err)
	}
	if published := git(origin, "rev-parse", "refs/heads/main"); published != committed.Head {
		t.Fatalf("local test origin received the wrong commit: %s", published)
	}

	var peers []contract.FeatureCatalog
	for len(peers) == 0 {
		peers = callWorkflowCapability[[]contract.FeatureCatalog](t, ctx, first, "dockpipe.remote.catalog", struct{}{})
		if len(peers) == 0 {
			waitForRESTFixture(t, ctx)
		}
	}
	paired := api.RemoteGitRequest{Target: peers[0].Target, Root: "project", Request: api.GitRequest{Action: "status"}}
	prepared, err := caller.PrepareRemoteGit(ctx, paired)
	if err != nil || prepared.Target != paired.Target || prepared.Action != "git.status" || prepared.Root != paired.Root {
		t.Fatalf("unexpected prepared paired request: %+v, %v", prepared, err)
	}
	for _, action := range []string{"stage", "push"} {
		paired.Request.Action = action
		_, err = caller.PrepareRemoteGit(ctx, paired)
		requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	}
	if _, err := caller.SubmitRemoteFeature(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	second := api.NewClient(base, callerToken, nil)
	for {
		operation, err := second.RemoteFeatureStatus(ctx, prepared)
		if err != nil {
			t.Fatal(err)
		}
		if operation.Result != nil {
			var snapshot api.GitSnapshot
			err := json.Unmarshal(operation.Result.Payload, &snapshot)
			if operation.Status != "success" || err != nil || snapshot.Head != committed.Head {
				t.Fatalf("paired Git did not return the committed workspace: %+v, %v", operation.Result, err)
			}
			break
		}
		waitForRESTFixture(t, ctx)
	}
}

func clearRESTGitConfigOverrides(t *testing.T) {
	t.Helper()
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if name == "GIT_CONFIG_COUNT" || name == "GIT_CONFIG_PARAMETERS" ||
			strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_") {
			// Record the inherited value for cleanup before unsetting it.
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatalf("could not unset %s: %v", name, err)
			}
		}
	}
}
