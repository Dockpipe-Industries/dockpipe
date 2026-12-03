//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPEnvironmentDefinitionsMatchDesktopCLI(t *testing.T) {
	const token = "fixture-environment-list-00000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-list-operator-000000000000000")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	t.Setenv("DOCKER_HOST", "unix:///fixture/docker.sock")
	t.Setenv("DOCKER_CONTEXT", "")

	workspace := t.TempDir()
	const source = "schema: dockpipe.environment/v1\nname: fixture\nkind: container\nprovision:\n  workflow: example\n"
	personal, err := personalEnvironmentPath("fixture", true)
	if err != nil {
		t.Fatal(err)
	}
	explicit := filepath.Join(workspace, "definition.yaml")
	invalid := filepath.Join(workspace, "invalid.yaml")
	for path, text := range map[string]string{personal: source, explicit: source, invalid: "kind: ["} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	instance, _, err := environmentInstanceForDefinition(explicit)
	if err != nil {
		t.Fatal(err)
	}
	containerID := strings.Repeat("a", 64)
	docker := filepath.Join(t.TempDir(), "docker")
	fixture := `#!/bin/sh
set -eu
test "$1" = --host
test "$2" = unix:///fixture/docker.sock
test "$3" = container
test "$4" = ls
test "$8" = "label=com.dockpipe.environment.instance=` + instance.ID + `"
printf '%s\n' '{"ID":"` + containerID + `","State":"running"}'
`
	if err := os.WriteFile(docker, []byte(fixture), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKPIPE_DOCKER_BIN", docker)
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["environments"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, token, nil)
	session := connectWorkflowMCP(t, ctx, base, token)
	defer session.Close()

	missing := filepath.Join(workspace, "missing.yaml")
	cli, err := captureStdout(t, func() error {
		return cmdEnvironment([]string{"definitions", "--observe", "--file", explicit, "--file", invalid, "--file", missing}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	var desktop struct {
		Definitions []managedenvironment.DefinitionEntry
	}
	if err := json.Unmarshal([]byte(cli), &desktop); err != nil {
		t.Fatal(err)
	}

	request := api.EnvironmentListRequest{Paths: []string{"definition.yaml", "definition.yaml", "invalid.yaml", "missing.yaml"}, Observe: true}
	rest, err := sdk.EnvironmentDefinitions(ctx, request)
	if err != nil || !reflect.DeepEqual(rest, desktop.Definitions) {
		t.Fatalf("REST environment inventory differed from Desktop CLI: %+v vs %+v, %v", rest, desktop.Definitions, err)
	}
	if len(rest) != 4 || rest[1].Runtime == nil || rest[1].Runtime.ContainerID != containerID || rest[1].Runtime.State != "running" ||
		rest[2].Error != "invalid" || rest[3].Error != "missing" {
		t.Fatalf("unexpected definitions and observations: %+v", rest)
	}
	viaMCP := callWorkflowMCP[struct {
		Result []managedenvironment.DefinitionEntry
	}](t, ctx, session, "dockpipe.environment.list", request).Result
	if !reflect.DeepEqual(viaMCP, rest) {
		t.Fatalf("MCP environment inventory differed from REST: %+v vs %+v", viaMCP, rest)
	}
	legacy, err := sdk.EnvironmentList(ctx)
	if err != nil || len(legacy) != 1 || legacy[0].Path != personal || legacy[0].Runtime != nil {
		t.Fatalf("legacy personal-only listing changed: %+v, %v", legacy, err)
	}

	_, err = sdk.EnvironmentDefinitions(ctx, api.EnvironmentListRequest{Paths: []string{"../escape.yaml"}})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	if err := os.Symlink(personal, filepath.Join(workspace, "linked.yaml")); err != nil {
		t.Fatal(err)
	}
	linked, err := sdk.EnvironmentDefinitions(ctx, api.EnvironmentListRequest{Paths: []string{"linked.yaml"}})
	if err != nil || len(linked) != 2 || linked[1].Error != "invalid" || linked[1].Definition != nil {
		t.Fatalf("inventory followed a workspace symlink: %+v, %v", linked, err)
	}
}
