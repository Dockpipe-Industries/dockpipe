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
	"dockpipe/src/lib/domain/telemetry"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPDockerNativeLifecycle(t *testing.T) {
	image := os.Getenv("DOCKPIPE_TEST_DOCKER_IMAGE_ID")
	if image == "" {
		t.Skip("set DOCKPIPE_TEST_DOCKER_IMAGE_ID to a known local image ID with a POSIX shell")
	}
	digest, ok := strings.CutPrefix(image, "sha256:")
	if !ok || len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "" {
		t.Fatal("Docker qualification requires an exact local image ID")
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	const socket = "unix:///var/run/docker.sock"
	t.Setenv("DOCKER_HOST", socket)
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("DOCKPIPE_DOCKER_BIN", docker)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	const token = "fixture-docker-lifecycle-caller-000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-docker-lifecycle-operator-0000000")

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	allowed := createMCPDockerLifecycleContainer(t, ctx, docker, socket, image)
	ungranted := createMCPDockerLifecycleContainer(t, ctx, docker, socket, image)
	workerRoot := filepath.Join(t.TempDir(), "worker")
	err = remote.SaveFeaturePermissions(workerRoot, remote.FeaturePermissions{
		Schema: contract.FeatureVersion, DockerRead: true, DockerControl: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{
		{Feature: "containers.read", Scope: "limit", Containers: []string{allowed}},
		{Feature: "containers.control", Scope: "limit", Containers: []string{allowed}},
	}
	state := startMCPPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
	configuration, err := json.Marshal(mcpCapabilityConfig{
		Enable: []string{"remote", "containers.read", "containers.control"}, ScopedState: state,
	})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, configuration, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", t.TempDir(), "--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, token, nil)
	session := connectWorkflowMCP(t, ctx, base, token)
	defer session.Close()

	inventory, err := sdk.ContainerInventory(ctx)
	if err != nil || !inventory.Available || !slices.ContainsFunc(inventory.Containers, func(entry telemetry.DockerContainer) bool {
		return entry.ID == allowed && entry.State == "created"
	}) {
		t.Fatalf("local inventory did not contain the exact fixture in its initial state: available=%t, error=%v", inventory.Available, err)
	}
	start := callWorkflowMCP[struct {
		Result telemetry.ContainerControlResult
	}](t, ctx, session,
		"dockpipe.containers.control", telemetry.ContainerControlRequest{Action: "start", Container: allowed}).Result
	if start.Action != "start" || start.Container != allowed {
		t.Fatalf("local start did not retain the fixture identity: %+v", start)
	}
	assertMCPDockerFixtureState(t, ctx, sdk, allowed, "running")
	awaitMCPDockerFixtureLogs(t, ctx, sdk, allowed, 1)

	var targets []api.RemoteContainerTarget
	for len(targets) == 0 {
		targets, err = sdk.RemoteContainerCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(targets) == 0 {
			waitForMCPFixture(t, ctx)
		}
	}
	if len(targets) != 1 || !slices.Equal(targets[0].ReadIDs, []string{allowed}) || !slices.Equal(targets[0].ControlIDs, []string{allowed}) {
		t.Fatalf("unexpected paired Docker grant: %+v", targets)
	}
	target := targets[0].Target
	_, err = sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "start", Container: ungranted})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	_, err = sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "inspect", Kind: "container", Object: ungranted})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	scoped, err := sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "snapshot"})
	if err != nil {
		t.Fatal(err)
	}
	filtered := awaitMCPContainerFeature[telemetry.DockerSnapshot](t, ctx, sdk, scoped)
	if !filtered.Available || len(filtered.Containers) != 1 || filtered.Containers[0].ID != allowed || filtered.Containers[0].State != "running" {
		t.Fatalf("paired native inventory did not return the exact granted running container: %+v", filtered)
	}

	restart := callWorkflowMCP[struct{ Result contract.FeatureRequest }](t, ctx, session,
		"dockpipe.containers.remote.prepare", api.RemoteContainerRequest{Target: target, Action: "restart", Container: allowed}).Result
	if _, err := sdk.SubmitRemoteFeature(ctx, restart); err != nil {
		t.Fatal(err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	reconnected := connectWorkflowMCP(t, ctx, base, token)
	defer reconnected.Close()
	verifyMCPDockerRestart(t, ctx, reconnected, restart, allowed)
	retried, err := sdk.SubmitRemoteFeature(ctx, restart)
	if err != nil || retried.Request.ID != restart.ID || retried.Status != "success" {
		t.Fatalf("retry did not return the completed native restart receipt: %+v, %v", retried, err)
	}
	awaitMCPDockerFixtureLogs(t, ctx, sdk, allowed, 2)

	logIntent, err := sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{
		Target: target, Action: "logs", Kind: "container", Object: allowed,
	})
	if err != nil {
		t.Fatal(err)
	}
	logs := awaitMCPContainerFeature[telemetry.ContainerReadResult](t, ctx, sdk, logIntent)
	if logs.Object != allowed || strings.Count(logs.Logs, "dockpipe-mcp-docker-ready\n") != 2 {
		t.Fatalf("paired logs did not show exactly one restart of the granted container: object=%s", logs.Object)
	}

	stop, err := sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "stop", Container: allowed})
	if err != nil {
		t.Fatal(err)
	}
	stopped := awaitMCPContainerFeature[telemetry.ContainerControlResult](t, ctx, sdk, stop)
	if stopped.Action != "stop" || stopped.Container != allowed {
		t.Fatalf("paired stop did not retain the fixture identity: %+v", stopped)
	}
	assertMCPDockerFixtureState(t, ctx, sdk, allowed, "exited")
	assertMCPDockerFixtureState(t, ctx, sdk, ungranted, "created")
}

func verifyMCPDockerRestart(t *testing.T, ctx context.Context, session *mcp.ClientSession, intent contract.FeatureRequest, id string) {
	t.Helper()
	for {
		operation := callWorkflowMCP[struct{ Result contract.FeatureOperation }](t, ctx, session, "dockpipe.remote.status", intent).Result
		if operation.Request.ID != intent.ID || operation.Request.Target != intent.Target {
			t.Fatalf("reconnected client received a different operation: %+v", operation.Request)
		}
		if operation.Result != nil {
			var result telemetry.ContainerControlResult
			err := json.Unmarshal(operation.Result.Payload, &result)
			if operation.Status != "success" || err != nil || result.Action != "restart" || result.Container != id {
				t.Fatalf("paired restart did not return an exact native receipt: %+v, %+v, %v", operation.Result, result, err)
			}
			return
		}
		waitForMCPFixture(t, ctx)
	}
}

func createMCPDockerLifecycleContainer(t *testing.T, ctx context.Context, docker, socket, image string) string {
	t.Helper()
	command := exec.CommandContext(ctx, docker, "--host", socket, "create",
		"--pull", "never", "--network", "none", "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--pids-limit", "16", "--memory", "32m",
		"--user", "65534:65534", "--stop-timeout", "2", "--label", "com.dockpipe.fixture=mcp-native-lifecycle",
		"--entrypoint", "/bin/sh", image, "-c", "trap 'exit 0' TERM INT; printf 'dockpipe-mcp-docker-ready\\n'; while :; do sleep 1; done")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("could not create a network-isolated Docker fixture: %v: %s", err, output)
	}
	id := strings.TrimSpace(string(output))
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		t.Fatalf("Docker did not return an exact container ID: %q", id)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		output, err := exec.CommandContext(cleanup, docker, "--host", socket, "container", "rm", "--force", id).CombinedOutput()
		if err != nil {
			t.Errorf("could not remove the disposable Docker fixture %s: %v: %s", id, err, output)
		}
	})
	return id
}

func assertMCPDockerFixtureState(t *testing.T, ctx context.Context, sdk *api.Client, id, state string) {
	t.Helper()
	result, err := sdk.ContainerRead(ctx, telemetry.ContainerReadRequest{Action: "inspect", Kind: "container", Object: id})
	if err != nil {
		t.Fatal(err)
	}
	var inspected []struct {
		State struct{ Status string }
	}
	if err := json.Unmarshal(result.Inspect, &inspected); err != nil || len(inspected) != 1 || inspected[0].State.Status != state {
		t.Fatalf("unexpected fixture state, expected %q: %+v, %v", state, inspected, err)
	}
}

func awaitMCPDockerFixtureLogs(t *testing.T, ctx context.Context, sdk *api.Client, id string, count int) {
	t.Helper()
	for {
		result, err := sdk.ContainerRead(ctx, telemetry.ContainerReadRequest{Action: "logs", Kind: "container", Object: id})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(result.Logs, "dockpipe-mcp-docker-ready\n") >= count {
			return
		}
		waitForMCPFixture(t, ctx)
	}
}
