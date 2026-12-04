//go:build linux

package application

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/telemetry"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTDockerNativeLifecycle(t *testing.T) {
	image := os.Getenv("DOCKPIPE_TEST_DOCKER_IMAGE_ID")
	if image == "" {
		t.Skip("set DOCKPIPE_TEST_DOCKER_IMAGE_ID to a known local image ID with /bin/sh, stty, and sleep")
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
	t.Setenv("DOCKER_API_VERSION", "")
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	t.Setenv("DOCKPIPE_DOCKER_BIN", docker)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	const token = "fixture-docker-lifecycle-caller-000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-docker-lifecycle-operator-0000000")

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	allowed := createDockerLifecycleContainer(t, ctx, docker, socket, image)
	ungranted := createDockerLifecycleContainer(t, ctx, docker, socket, image)
	workerRoot := filepath.Join(t.TempDir(), "worker")
	err = remote.SaveFeaturePermissions(workerRoot, remote.FeaturePermissions{
		Schema: contract.FeatureVersion, DockerRead: true, DockerControl: true, DockerExec: true,
		ProcessRecovery: "host-reboot",
	})
	if err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{
		{Feature: "containers.read", Scope: "limit", Containers: []string{allowed}},
		{Feature: "containers.control", Scope: "limit", Containers: []string{allowed}},
		{Feature: "terminal.container", Scope: "limit", Containers: []string{allowed}},
	}
	state := startPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
	configuration, err := json.Marshal(workflowCapabilityConfig{
		Enable: []string{"remote", "containers.read", "containers.control", "terminal"}, ScopedState: state,
	})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, configuration, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", t.TempDir(), "--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, token, nil)
	session := api.NewClient(base, token, nil)

	inventory, err := sdk.ContainerInventory(ctx)
	if err != nil || !inventory.Available || !slices.ContainsFunc(inventory.Containers, func(entry telemetry.DockerContainer) bool {
		return entry.ID == allowed && entry.State == "created"
	}) {
		t.Fatalf("local inventory did not contain the exact fixture in its initial state: available=%t, error=%v", inventory.Available, err)
	}
	start := callWorkflowCapability[telemetry.ContainerControlResult](t, ctx, session,
		"dockpipe.containers.control", telemetry.ContainerControlRequest{Action: "start", Container: allowed})
	if start.Action != "start" || start.Container != allowed {
		t.Fatalf("local start did not retain the fixture identity: %+v", start)
	}
	awaitRESTDockerFixtureLogs(t, ctx, sdk, allowed, 1)
	assertRESTDockerFixtureState(t, ctx, sdk, allowed, "running")

	if _, err := sdk.ContainerControl(ctx, telemetry.ContainerControlRequest{Action: "start", Container: ungranted}); err != nil {
		t.Fatalf("could not start the ungranted fixture for the terminal access check: %v", err)
	}
	awaitRESTDockerFixtureLogs(t, ctx, sdk, ungranted, 1)
	assertRESTDockerFixtureState(t, ctx, sdk, ungranted, "running")
	qualifyEmbeddedDockerTerminal(t, ctx, token, allowed, ungranted)

	var targets []api.RemoteContainerTarget
	for len(targets) == 0 {
		targets, err = sdk.RemoteContainerCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(targets) == 0 {
			waitForRESTFixture(t, ctx)
		}
	}
	if len(targets) != 1 || !slices.Equal(targets[0].ReadIDs, []string{allowed}) || !slices.Equal(targets[0].ControlIDs, []string{allowed}) {
		t.Fatalf("unexpected paired Docker grant: %+v", targets)
	}
	target := targets[0].Target
	broker, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		t.Fatal(err)
	}
	defer broker.HTTP.CloseIdleConnections()

	qualifyDockerTerminal(t, ctx, sdk, broker, base, token, target, allowed, ungranted)
	_, err = sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "start", Container: ungranted})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	_, err = sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "inspect", Kind: "container", Object: ungranted})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	scoped, err := sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "snapshot"})
	if err != nil {
		t.Fatal(err)
	}
	filtered := awaitRESTContainerFeature[telemetry.DockerSnapshot](t, ctx, sdk, scoped)
	if !filtered.Available || len(filtered.Containers) != 1 || filtered.Containers[0].ID != allowed || filtered.Containers[0].State != "running" {
		t.Fatalf("paired native inventory did not return the exact granted running container: %+v", filtered)
	}

	restart := callWorkflowCapability[contract.FeatureRequest](t, ctx, session,
		"dockpipe.containers.remote.prepare", api.RemoteContainerRequest{Target: target, Action: "restart", Container: allowed})
	if _, err := sdk.SubmitRemoteFeature(ctx, restart); err != nil {
		t.Fatal(err)
	}
	reconnected := api.NewClient(base, token, nil)
	verifyRESTDockerRestart(t, ctx, reconnected, restart, allowed)
	retried, err := sdk.SubmitRemoteFeature(ctx, restart)
	if err != nil || retried.Request.ID != restart.ID || retried.Status != "success" {
		t.Fatalf("retry did not return the completed native restart receipt: %+v, %v", retried, err)
	}
	awaitRESTDockerFixtureLogs(t, ctx, sdk, allowed, 2)

	logIntent, err := sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{
		Target: target, Action: "logs", Kind: "container", Object: allowed,
	})
	if err != nil {
		t.Fatal(err)
	}
	logs := awaitRESTContainerFeature[telemetry.ContainerReadResult](t, ctx, sdk, logIntent)
	if logs.Object != allowed || strings.Count(logs.Logs, "dockpipe-mcp-docker-ready\n") != 2 {
		t.Fatalf("paired logs did not show exactly one restart of the granted container: object=%s", logs.Object)
	}

	stop, err := sdk.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "stop", Container: allowed})
	if err != nil {
		t.Fatal(err)
	}
	stopped := awaitRESTContainerFeature[telemetry.ContainerControlResult](t, ctx, sdk, stop)
	if stopped.Action != "stop" || stopped.Container != allowed {
		t.Fatalf("paired stop did not retain the fixture identity: %+v", stopped)
	}
	assertRESTDockerFixtureState(t, ctx, sdk, allowed, "exited")
	assertRESTDockerFixtureState(t, ctx, sdk, ungranted, "running")
}

func qualifyEmbeddedDockerTerminal(t *testing.T, ctx context.Context, token, allowed, ungranted string) {
	t.Helper()
	config := workflowCapabilityConfig{
		Enable: []string{"terminal", "containers.read"}, LocalContainerTerminals: []string{allowed},
		LocalTerminalState: filepath.Join(t.TempDir(), "worker-state"),
	}
	path := filepath.Join(t.TempDir(), "capabilities.json")
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	base, stop := startWorkflowAPITestServer(t, ctx, "--workdir", t.TempDir(),
		"--allow-submitted-workflows", "--capabilities-file", path)
	defer stop()
	sdk := api.NewClient(base, token, nil)
	catalog, err := sdk.TerminalCatalog(ctx)
	if err != nil || len(catalog) != 1 || len(catalog[0].Roots) != 0 {
		t.Fatalf("embedded Docker-only config did not expose just its exact container terminal: %+v, %v", catalog, err)
	}
	_, err = sdk.PrepareTerminal(ctx, api.TerminalOpenInput{
		Target: catalog[0].Target, Epoch: catalog[0].Epoch, Root: "workspace", Columns: 80, Rows: 24,
	})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	qualifyDockerTerminal(t, ctx, sdk, nil, base, token, catalog[0].Target, allowed, ungranted)
}

func qualifyDockerTerminal(t *testing.T, ctx context.Context, sdk *api.Client, broker *remote.Client, endpoint, token string,
	target contract.FeatureTarget, allowed, ungranted string) {
	t.Helper()
	first := api.NewClient(endpoint, token, nil)
	var targets []api.TerminalTarget
	for len(targets) == 0 {
		targets = callWorkflowCapability[[]api.TerminalTarget](t, ctx, first, "dockpipe.terminal.catalog", struct{}{})
		if len(targets) == 0 {
			waitForRESTFixture(t, ctx)
		}
	}
	if len(targets) != 1 || targets[0].Target != target || !targets[0].DockerExec ||
		!slices.Equal(targets[0].Containers, []string{allowed}) {
		t.Fatalf("terminal catalog advertised an unexpected container or target: %+v", targets)
	}
	selection := api.TerminalOpenInput{
		Target: target, Epoch: targets[0].Epoch, Container: ungranted, Shell: "/bin/sh", Columns: 80, Rows: 24,
	}
	_, err := sdk.PrepareTerminal(ctx, selection)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	selection.Container = allowed
	intent, err := sdk.PrepareTerminal(ctx, selection)
	if err != nil || intent.Container != allowed {
		t.Fatalf("terminal preparation lost the allowed container: %+v, %v", intent, err)
	}
	forged := intent
	forged.Container = ungranted
	forged.ID, err = forged.Digest()
	if err != nil || forged.Validate() != nil {
		t.Fatalf("could not construct a valid but ungranted terminal intent: %v", err)
	}
	// REST intentionally uses a generic rejection for broker operation failures.
	_, err = sdk.OpenTerminal(ctx, forged)
	var failure *api.APIError
	if !errors.As(err, &failure) || failure.Status != http.StatusUnprocessableEntity ||
		failure.Message != "Dockpipe could not complete the capability operation" {
		t.Fatalf("unexpected REST rejection for an ungranted running container: %v", err)
	}
	if broker != nil {
		_, err := broker.OpenTerminal(ctx, forged)
		if !remote.IsAccessDenied(err) {
			t.Fatalf("paired broker did not deny the ungranted container: %v", err)
		}
	}
	opened := callRESTTerminal(t, ctx, first, "open", intent)
	ref := opened.Reference
	if ref != intent.Reference() || ref.Validate() != nil {
		t.Fatalf("terminal returned a different session identity: %+v", opened)
	}
	second := api.NewClient(endpoint, token, nil)
	awaitRESTTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "running" })

	initial, err := sdk.ReadTerminal(ctx, contract.TerminalRead{Reference: ref})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sdk.ResizeTerminal(ctx, contract.TerminalResize{Reference: ref, Rows: 31, Columns: 97}); err != nil {
		t.Fatal(err)
	}
	input := contract.TerminalInput{Reference: ref, Sequence: 1, Data: []byte("stty size; printf '__%s__\\n' DOCKPIPE_CONTAINER_PTY\n")}
	callRESTTerminal(t, ctx, second, "input", input)
	view := awaitRESTTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool {
		return view.AckSequence == 1 && bytes.Contains(view.Data, []byte("__DOCKPIPE_CONTAINER_PTY__\r\n"))
	})
	if !bytes.Contains(view.Data, []byte("31 97\r\n")) || view.End <= initial.End {
		t.Fatalf("container terminal did not apply the resize and advance its cursor: %q", view.Data)
	}
	suffix, err := sdk.ReadTerminal(ctx, contract.TerminalRead{Reference: ref, Cursor: view.End})
	if err != nil || bytes.Contains(suffix.Data, []byte("__DOCKPIPE_CONTAINER_PTY__\r\n")) {
		t.Fatalf("terminal cursor replayed previously consumed output: %q, %v", suffix.Data, err)
	}

	callRESTTerminal(t, ctx, second, "close", ref)
	awaitRESTTerminal(t, ctx, second, ref, func(view contract.TerminalView) bool { return view.State == "closed" })
	released, err := sdk.ReleaseTerminal(ctx, ref)
	if err != nil || released.Reference != ref || released.State != "closed" || len(released.Data) != 0 {
		t.Fatalf("terminal did not confirm exact release and discard retained output: %+v, %v", released, err)
	}
	assertRESTDockerFixtureState(t, ctx, sdk, allowed, "running")
}

func verifyRESTDockerRestart(t *testing.T, ctx context.Context, session *api.Client, intent contract.FeatureRequest, id string) {
	t.Helper()
	for {
		operation := callWorkflowCapability[contract.FeatureOperation](t, ctx, session, "dockpipe.remote.status", intent)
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
		waitForRESTFixture(t, ctx)
	}
}

func createDockerLifecycleContainer(t *testing.T, ctx context.Context, docker, socket, image string) string {
	t.Helper()
	name := "dockpipe-mcp-native-lifecycle-" + strings.ToLower(rand.Text())
	label := "com.dockpipe.fixture=" + name
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		find := exec.CommandContext(cleanup, docker, "--host", socket, "container", "ls", "--all", "--quiet", "--no-trunc",
			"--filter", "name=^/"+name+"$", "--filter", "label="+label)
		var diagnostics bytes.Buffer
		find.Stderr = &diagnostics
		output, err := find.Output()
		if err != nil {
			t.Errorf("could not locate the disposable Docker fixture %s: %v: %s", name, err, &diagnostics)
			return
		}

		id := strings.TrimSpace(string(output))
		if id == "" {
			return
		}
		if !validDockerFixtureID(id) {
			t.Errorf("Docker did not identify exactly one disposable fixture %s: %q", name, id)
			return
		}
		output, err = exec.CommandContext(cleanup, docker, "--host", socket, "container", "rm", "--force", "--volumes", id).CombinedOutput()
		if err != nil {
			t.Errorf("could not remove the disposable Docker fixture %s: %v: %s", id, err, output)
		}
	})

	const fixtureScript = `for utility in stty sleep; do
    if ! command -v "$utility" >/dev/null; then
        printf 'dockpipe-fixture-missing-tool: %s\n' "$utility"
        exit 1
    fi
done
trap 'exit 0' TERM INT
printf 'dockpipe-mcp-docker-ready\n'
while :; do sleep 1; done`

	command := exec.CommandContext(ctx, docker, "--host", socket, "create", "--name", name,
		"--pull", "never", "--log-driver=local", "--network", "none", "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--pids-limit", "16", "--memory", "32m",
		"--user", "65534:65534", "--stop-timeout", "2", "--label", label,
		"--entrypoint", "/bin/sh", image, "-c", fixtureScript)
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	output, err := command.Output()
	if err != nil {
		t.Fatalf("could not create a network-isolated Docker fixture: %v: %s", err, &diagnostics)
	}
	id := strings.TrimSpace(string(output))
	if !validDockerFixtureID(id) {
		t.Fatalf("Docker did not return an exact container ID: %q (stderr: %s)", id, &diagnostics)
	}
	return id
}

func validDockerFixtureID(id string) bool {
	return len(id) == 64 && strings.Trim(id, "0123456789abcdef") == ""
}

func assertRESTDockerFixtureState(t *testing.T, ctx context.Context, sdk *api.Client, id, state string) {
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

func awaitRESTDockerFixtureLogs(t *testing.T, ctx context.Context, sdk *api.Client, id string, count int) {
	t.Helper()
	for {
		result, err := sdk.ContainerRead(ctx, telemetry.ContainerReadRequest{Action: "logs", Kind: "container", Object: id})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(result.Logs, "dockpipe-fixture-missing-tool:") {
			t.Fatalf("Docker test image does not provide the required utilities: %s", result.Logs)
		}
		if strings.Count(result.Logs, "dockpipe-mcp-docker-ready\n") >= count {
			return
		}
		waitForRESTFixture(t, ctx)
	}
}
