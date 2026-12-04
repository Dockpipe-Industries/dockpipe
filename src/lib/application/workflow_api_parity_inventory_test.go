//go:build linux

package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestWorkflowAPIRouteInventoryMatchesPublicRoutes(t *testing.T) {
	const token = "fixture-inventory-token-0000000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", token)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-inventory-operator-000000000000")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	workspace := t.TempDir()
	config := writeWorkflowAPICapabilitiesFixture(t, workspace)
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace,
		"--allow-submitted-workflows", "--allow-cli-invocations", "--capabilities-file", config)

	sdk := api.NewClient(base, token, nil)
	capabilities, err := sdk.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rest := make(map[string]bool, len(capabilities))
	for _, capability := range capabilities {
		if rest[capability.Name] {
			t.Fatalf("duplicate REST capability: %s", capability.Name)
		}
		rest[capability.Name] = true
	}

	data, err := os.ReadFile("../../../docs/runtime/mcp-parity.md")
	if err != nil {
		t.Fatal(err)
	}
	_, inventory, found := strings.Cut(string(data), "\n## Exposed routes\n")
	if !found {
		t.Fatal("missing exposed routes inventory")
	}
	inventory, _, _ = strings.Cut(inventory, "\n## ")
	for _, line := range strings.Split(inventory, "\n") {
		if !strings.HasPrefix(line, "| `dockpipe.") && !strings.HasPrefix(line, "| — | ") {
			continue
		}
		fields := strings.Split(line, "|")
		if len(fields) != 6 {
			t.Fatalf("invalid route entry: %s", line)
		}
		tool := strings.Trim(fields[1], " `")
		route := strings.Trim(fields[2], " `")
		for methodName := range strings.SplitSeq(fields[3], ",") {
			method := strings.Trim(methodName, " `")
			if _, found := reflect.TypeFor[*api.Client]().MethodByName(method); !found {
				t.Errorf("route %s names missing SDK method %s", route, method)
			}
		}
		if route == "Capability" {
			if !rest[tool] {
				t.Errorf("REST capability %s was missing or duplicated", tool)
			}
			delete(rest, tool)
		} else {
			verifyRESTInventoryRoute(t, ctx, base, route)
		}
	}
	if len(rest) != 0 {
		t.Fatalf("active REST capabilities missing from the inventory: %v", rest)
	}
}

func writeWorkflowAPICapabilitiesFixture(t *testing.T, workspace string) string {
	t.Helper()
	state := t.TempDir()
	config := filepath.Join(workspace, "capabilities.json")
	scopedStateJSON, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	options := `{"scoped_remote_state":` + string(scopedStateJSON) + `,
		"enable":["activity.read","scope.read","sessions.read","workspaces.read","catalog","workflows.read","workflows.run","packages.read","packages.catalog","packages.install","packages.remove","packages.clone","dependencies.review","commands","files.read","files.write","git.read","git.write","git.publish",
			"environments","environments.write","environments.apply","environments.access.preview","system","containers.read",
			"containers.control","remote","desktop","terminal","browser","mcp.admin.read"],
		"command_profiles":{"probe":{"executable":"/bin/echo","arguments":["inventory"]}}}`

	if err := os.WriteFile(config, []byte(options), 0o600); err != nil {
		t.Fatal(err)
	}
	return config
}

func verifyRESTInventoryRoute(t *testing.T, ctx context.Context, base, route string) {
	t.Helper()
	verb, path, found := strings.Cut(route, " ")
	if !found {
		t.Fatalf("invalid REST route in inventory: %s", route)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodOptions, base+"/api/v1"+strings.ReplaceAll(path, "{id}", "inventory-id"), nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed ||
		!slices.Contains(strings.Split(response.Header.Get("Allow"), ", "), verb) {
		t.Errorf("REST route %s is missing: status %d, allowed methods %q", route, response.StatusCode, response.Header.Get("Allow"))
	}
}
