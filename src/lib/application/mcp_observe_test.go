//go:build linux

package application

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/telemetry"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPSystemAndContainerScopes(t *testing.T) {
	const callerToken = "fixture-observability-caller-00000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-observability-operator-0000000000")
	ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
	defer cancel()
	allowed, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	effects := installMCPDockerFixture(t, allowed, other)
	workerRoot := filepath.Join(t.TempDir(), "worker")
	permissions := remote.FeaturePermissions{Schema: contract.FeatureVersion, ProcessRecovery: "host-reboot", DockerRead: true, DockerControl: true}
	if err := remote.SaveFeaturePermissions(workerRoot, permissions); err != nil {
		t.Fatal(err)
	}
	if err := remote.WritePrivate(filepath.Join(workerRoot, "monitoring.json"), remote.MonitoringPermission{System: true, Docker: true}); err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{
		{Feature: "monitoring.system"},
		{Feature: "containers.read", Scope: "limit", Containers: []string{allowed}},
		{Feature: "containers.control", Scope: "limit", Containers: []string{allowed}},
	}
	state := startMCPPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
	configPath := filepath.Join(t.TempDir(), "observability.json")
	config, err := json.Marshal(map[string]any{"enable": []string{"remote", "system", "containers.read", "containers.control"}, "scoped_remote_state": state})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", t.TempDir(), "--allow-submitted-workflows", "--capabilities-file", configPath)
	caller := api.NewClient(base, callerToken, nil)
	session := connectWorkflowMCP(t, ctx, base, callerToken)
	defer session.Close()

	local, err := caller.SystemSnapshot(ctx)
	if err != nil || local.Schema == "" || local.Machine == "" {
		t.Fatalf("unexpected local system snapshot: %+v, %v", local, err)
	}
	inventory, err := caller.ContainerInventory(ctx)
	if err != nil || !inventory.Available || len(inventory.Containers) != 2 {
		t.Fatalf("local inventory did not return both fixture containers: %+v, %v", inventory, err)
	}
	logs, err := caller.ContainerRead(ctx, telemetry.ContainerReadRequest{Action: "logs", Kind: "container", Object: allowed})
	if err != nil || logs.Logs != "fixture container log\n" {
		t.Fatalf("unexpected local Docker logs: %+v, %v", logs, err)
	}
	if _, err := caller.ContainerControl(ctx, telemetry.ContainerControlRequest{Action: "start", Container: allowed}); err != nil {
		t.Fatal(err)
	}

	nodes, err := caller.RemoteSystemCatalog(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Access == nil || !nodes[0].Access.MonitoringSystem || nodes[0].Access.MonitoringContainers {
		t.Fatalf("wrong monitoring grants: %+v, %v", nodes, err)
	}
	request := contract.MonitoringRequest{Node: nodes[0].Node, Fingerprint: nodes[0].Fingerprint}
	for {
		observed := callWorkflowMCP[struct{ Result telemetry.MachineSnapshot }](t, ctx, session, "dockpipe.system.remote.snapshot", request).Result
		if observed.State == "live" {
			if observed.Node != request.Node || observed.Execution == nil || observed.Docker != nil {
				t.Fatalf("paired monitoring crossed the scoped categories: %+v", observed)
			}
			break
		}
		waitForMCPFixture(t, ctx)
	}
	_, err = caller.RemoteSystemSnapshot(ctx, contract.MonitoringRequest{Node: request.Node, Fingerprint: other})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	var targets []api.RemoteContainerTarget
	for len(targets) == 0 {
		targets, err = caller.RemoteContainerCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(targets) == 0 {
			waitForMCPFixture(t, ctx)
		}
	}
	if len(targets) != 1 || !slices.Equal(targets[0].ReadIDs, []string{allowed}) || !slices.Equal(targets[0].ControlIDs, []string{allowed}) {
		t.Fatalf("wrong projected Docker grants: %+v", targets)
	}
	target := targets[0].Target
	for _, denied := range []api.RemoteContainerRequest{
		{Target: target, Action: "inspect", Kind: "container", Object: other},
		{Target: target, Action: "stop", Container: other},
	} {
		_, err := caller.PrepareRemoteContainer(ctx, denied)
		requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	}
	intent, err := caller.PrepareRemoteContainer(ctx, api.RemoteContainerRequest{Target: target, Action: "snapshot"})
	if err != nil {
		t.Fatal(err)
	}
	filtered := awaitMCPContainerFeature[telemetry.DockerSnapshot](t, ctx, caller, intent)
	if !filtered.Available || len(filtered.Containers) != 1 || filtered.Containers[0].ID != allowed {
		t.Fatalf("broker inventory included an ungranted container: %+v", filtered)
	}
	intent = callWorkflowMCP[struct{ Result contract.FeatureRequest }](t, ctx, session, "dockpipe.containers.remote.prepare",
		api.RemoteContainerRequest{Target: target, Action: "restart", Container: allowed}).Result
	control := awaitMCPContainerFeature[telemetry.ContainerControlResult](t, ctx, caller, intent)
	if control.Action != "restart" || control.Container != allowed {
		t.Fatalf("unexpected paired Docker control result: %+v", control)
	}
	commands, err := os.ReadFile(effects)
	if err != nil || string(commands) != "start "+allowed+"\nrestart "+allowed+"\n" {
		t.Fatalf("fixture did not receive only the permitted control operations: %q, %v", commands, err)
	}
}

func awaitMCPContainerFeature[Output any](t *testing.T, ctx context.Context, client *api.Client, request contract.FeatureRequest) Output {
	t.Helper()
	if _, err := client.SubmitRemoteFeature(ctx, request); err != nil {
		t.Fatal(err)
	}
	for {
		operation, err := client.RemoteFeatureStatus(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		if operation.Result != nil {
			if operation.Status != "success" {
				t.Fatalf("paired Docker operation failed: %+v", operation.Result)
			}
			var output Output
			if err := json.Unmarshal(operation.Result.Payload, &output); err != nil {
				t.Fatal(err)
			}
			return output
		}
		waitForMCPFixture(t, ctx)
	}
}

func installMCPDockerFixture(t *testing.T, allowed, other string) string {
	t.Helper()
	root := t.TempDir()
	executable, effects := filepath.Join(root, "docker"), filepath.Join(root, "effects")
	script := fmt.Sprintf(`#!/bin/sh
[ -z "$DOCKPIPE_MCP_TOKEN$DOCKPIPE_MCP_OPERATOR_TOKEN" ] || exit 9
case "$*" in
  "container ls "*)
    printf '%%s\n' '{"ID":"%s","Names":"allowed"}' '{"ID":"%s","Names":"hidden"}' ;;
  "network ls "*|"volume ls "*|"container inspect --format "*) ;;
  "container logs "*) printf 'fixture container log\n' ;;
  "info --format "*) printf 'fixture-daemon\n' ;;
  "container start %s"|"container restart %s") printf '%%s %%s\n' "$2" "$3" >> "$TEST_DOCKER_EFFECTS" ;;
  *) exit 8 ;;
esac
`, allowed, other, allowed, allowed)
	if err := os.WriteFile(executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKPIPE_DOCKER_BIN", executable)
	t.Setenv("TEST_DOCKER_EFFECTS", effects)
	return effects
}
