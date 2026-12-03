//go:build linux

package application

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain/packagecontract"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPCatalogMatchesCLIAndSDK(t *testing.T) {
	const token = "fixture-catalog-token-00000000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-catalog-operator-0000000000000")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	workspace := t.TempDir()
	provider := filepath.Join(infrastructure.DockpipeDirRel, "internal", "packages", "resolvers", "fixture.resources")
	files := map[string]string{
		"dockpipe.config.json":                 `{}`,
		"capabilities.json":                    `{"enable":["catalog"]}`,
		"workflows/hello/config.yml":           "name: hello\ntitle: Catalog fixture\nsteps: []\n",
		filepath.Join(provider, "config.yml"):  "name: resolver\nsteps: []\n",
		filepath.Join(provider, "profile"):     "PRIVATE=do-not-include-resolver-value\n",
		filepath.Join(provider, "package.yml"): "schema: 1\nkind: resolver\nname: fixture.resources\nsurface: surface.json\n",
		filepath.Join(provider, "surface.json"): `{"schema":1,"id":"fixture.resources","title":"Fixture resources",
			"snapshot":"snapshot.yml","actions":[{"id":"refresh","title":"Refresh","scope":"surface","workflow":"snapshot.yml"}]}`,
		filepath.Join(provider, "snapshot.yml"): "name: snapshot\nsteps: []\n",
	}
	for name, source := range files {
		path := filepath.Join(workspace, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cli, err := captureStdout(t, func() error {
		return cmdCatalog([]string{"list", "--workdir", workspace, "--format", "json"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cli, "do-not-include-resolver-value") {
		t.Fatal("the resolver catalog exposed a private profile value")
	}
	var expected packagecontract.Catalog
	if err := json.Unmarshal([]byte(cli), &expected); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(expected.Workflows, func(workflow packagecontract.CatalogWorkflow) bool {
		return workflow.WorkflowID == "hello" && workflow.DisplayName == "Catalog fixture"
	}) {
		t.Fatalf("workflow missing from fixture catalog: %+v", expected.Workflows)
	}
	if !slices.ContainsFunc(expected.ResolverDetails, func(resolver packagecontract.ResolverMetadata) bool {
		return resolver.Name == "fixture.resources" && resolver.Surface != nil && len(resolver.Surface.Actions) == 1 &&
			resolver.Surface.Actions[0].Workflow == filepath.Join(workspace, provider, "snapshot.yml")
	}) {
		t.Fatalf("typed package surface missing from fixture catalog: %+v", expected.ResolverDetails)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows",
		"--capabilities-file", filepath.Join(workspace, "capabilities.json"))
	sdk := api.NewClient(base, token, nil)
	actual, err := sdk.Catalog(ctx)
	if err != nil || !reflect.DeepEqual(actual, expected) {
		t.Fatalf("REST catalog differs from CLI output: %+v, %v", actual, err)
	}
	session := connectWorkflowMCP(t, ctx, base, token)
	defer session.Close()
	fromMCP := callWorkflowMCP[struct{ Result packagecontract.Catalog }](t, ctx, session, "dockpipe.catalog.list", struct{}{}).Result
	if !reflect.DeepEqual(fromMCP, expected) {
		t.Fatalf("MCP catalog differs from CLI output: %+v", fromMCP)
	}
}
