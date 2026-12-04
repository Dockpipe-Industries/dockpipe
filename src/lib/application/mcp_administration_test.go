//go:build linux

package application

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	mcpmodel "dockpipe/src/lib/model/mcp"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const mcpAdminTestToken = "fixture-mcp-admin-caller-00000000000000"
const mcpAdminOperatorToken = "fixture-mcp-admin-operator-00000000000"

func TestRESTAdministrationInspectsWorkspaceWithoutActivation(t *testing.T) {
	t.Setenv("DOCKPIPE_API_TOKEN", mcpAdminTestToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", mcpAdminOperatorToken)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	workspace := t.TempDir()
	const configuration = `{"schema":1,"secrets":{"environments":{"remote":{"resolver":"never-execute","bindings":{"API_KEY":"private-reference"}}}},
		"mcp":{"servers":{"fixture":{"transport":"streamable-http","remote":{"url":"https://never-connect.example.test/mcp",
			"secret_environment":"remote","header_bindings":{"Authorization":"API_KEY"}}}}}}`
	configPath := filepath.Join(workspace, "dockpipe.config.json")
	if err := os.WriteFile(configPath, []byte(configuration+strings.Repeat(" ", 1<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(config, []byte(`{"enable":["mcp.admin.read"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(workspace, "fixture.mcpb")
	digest := writeRESTAdministrationFixture(t, archive)
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", config)
	sdk := api.NewClient(base, mcpAdminTestToken, nil)
	session := api.NewClient(base, mcpAdminTestToken, nil)

	result, err := sdk.ValidateMCPConfig(ctx)
	if err != nil || !result.Valid || result.ConfiguredServers != 1 || result.ServersStarted {
		t.Fatalf("unexpected validation result: %+v, %v", result, err)
	}
	fromCapability := callWorkflowCapability[mcpmodel.ProjectValidation](t, ctx, session, "dockpipe.mcp.config.validate", struct{}{})
	if result != fromCapability {
		t.Fatalf("MCP and REST validation differed: %+v, %+v", fromCapability, result)
	}
	var cli bytes.Buffer
	if err := runMCP(ctx, []string{"config", "validate", "--workdir", workspace}, &cli, nil); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(result)
	if err != nil || string(encoded) != strings.TrimSpace(cli.String()) || strings.Contains(string(encoded), "private-reference") {
		t.Fatalf("CLI and REST summaries differed: %s, %s, %v", cli.String(), encoded, err)
	}

	input := mcpmodel.BundleInspectRequest{Path: "fixture.mcpb", SHA256: digest, Platform: "linux", Architecture: "amd64"}
	bundle, err := sdk.InspectMCPBundle(ctx, input)
	if err != nil || bundle.Executed || bundle.Name != "fixture" || bundle.SHA256 != digest || bundle.EntryPoint != "server" {
		t.Fatalf("unexpected bundle inspection: %+v, %v", bundle, err)
	}
	capabilityBundle := callWorkflowCapability[mcpmodel.BundleInspection](t, ctx, session, "dockpipe.mcp.bundle.inspect", input)
	if !reflect.DeepEqual(capabilityBundle, bundle) {
		t.Fatalf("MCP and REST bundle results differed: %+v, %+v", capabilityBundle, bundle)
	}
	cli.Reset()
	if err := runMCP(ctx, []string{"bundle", "inspect", "--path", archive, "--sha256", digest, "--platform", "linux", "--arch", "amd64"}, &cli, nil); err != nil {
		t.Fatal(err)
	}
	encoded, err = json.Marshal(bundle)
	if err != nil || string(encoded) != strings.TrimSpace(cli.String()) {
		t.Fatalf("CLI and REST archive inspection differed: %s, %s, %v", cli.String(), encoded, err)
	}

	outside := t.TempDir()
	outsideDigest := writeRESTAdministrationFixture(t, filepath.Join(outside, "outside.mcpb"))
	if err := os.Symlink(outside, filepath.Join(workspace, "linked")); err != nil {
		t.Fatal(err)
	}
	input.Path, input.SHA256 = "linked/outside.mcpb", outsideDigest
	_, err = sdk.InspectMCPBundle(ctx, input)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	input.Path, input.SHA256 = "fixture.mcpb", strings.Repeat("0", 64)
	_, err = sdk.InspectMCPBundle(ctx, input)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	if err := os.WriteFile(configPath, []byte(strings.Replace(configuration, "streamable-http", "unsupported", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = sdk.ValidateMCPConfig(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	if strings.Contains(err.Error(), "private-reference") || strings.Contains(err.Error(), "never-connect") {
		t.Fatalf("validation disclosed private configuration: %v", err)
	}

	if err := os.Truncate(configPath, maxMCPValidationBytes+1); err != nil {
		t.Fatal(err)
	}
	_, err = sdk.ValidateMCPConfig(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusRequestEntityTooLarge)
	if !strings.Contains(err.Error(), "8 MiB validation limit") {
		t.Fatalf("unexpected validation limit diagnostic: %v", err)
	}

	entries, err := os.ReadDir(workspace)
	if err != nil || len(entries) != 3 {
		t.Fatalf("inspection left files in the workspace: %v, %v", entries, err)
	}
}

func writeRESTAdministrationFixture(t *testing.T, path string) string {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, entry := range []struct {
		name    string
		content []byte
	}{
		{
			name: "manifest.json",
			content: []byte(`{"manifest_version":"0.3","name":"fixture","version":"1.0.0","description":"fixture",
				"author":{"name":"test"},"compatibility":{"platforms":["linux"]},
				"server":{"type":"binary","entry_point":"server","mcp_config":{"command":"${__dirname}/server","args":["--stdio"]}}}`),
		},
		{name: "server", content: neutralMCPBundleHeader()},
	} {
		member, err := writer.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(entry.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, archive.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archive.Bytes())
	return hex.EncodeToString(sum[:])
}

func neutralMCPBundleHeader() []byte {
	header := make([]byte, 64)
	copy(header, []byte{0x7f, 'E', 'L', 'F', 2, 1})
	header[18] = 62
	return header
}

type mcpAdministrationRegistryFixture struct{}

func (mcpAdministrationRegistryFixture) Search(_ context.Context, input mcpmodel.RegistrySearch) (mcpmodel.RegistryPage, error) {
	if input.Limit != 5 {
		return mcpmodel.RegistryPage{}, fmt.Errorf("unexpected page size %d", input.Limit)
	}
	return mcpmodel.RegistryPage{Servers: []mcpmodel.RegistryRecord{{Name: input.Search}}, NextCursor: input.Cursor}, nil
}

func (mcpAdministrationRegistryFixture) Versions(_ context.Context, name string) (mcpmodel.RegistryPage, error) {
	return mcpmodel.RegistryPage{Servers: []mcpmodel.RegistryRecord{{Name: name, Version: "1.0.0"}}}, nil
}

func (mcpAdministrationRegistryFixture) Version(_ context.Context, name, version string) (mcpmodel.RegistryRecord, error) {
	return mcpmodel.RegistryRecord{Name: name, Version: version}, nil
}

func TestRESTAdministrationRegistryUsesTypedRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	registry := make(workflowapi.Capabilities)
	if err := registerMCPAdministration(registry, t.TempDir(), mcpAdministrationRegistryFixture{}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	address := server.Listener.Addr().String()
	base := "http://" + address
	sdk := api.NewClient(base, mcpAdminTestToken, nil)
	service := workflowapi.NewService(ctx, "", nil, nil, nil)
	server.Config.Handler = workflowapi.RESTHandler(service, address, mcpAdminTestToken, mcpAdminOperatorToken, registry)
	server.Start()
	defer server.Close()
	session := api.NewClient(base, mcpAdminTestToken, nil)

	const name = "example.org/fixture"
	query := mcpmodel.RegistrySearch{Search: name, Cursor: "page-next", Limit: 5}
	page, err := sdk.SearchMCPRegistry(ctx, query)
	if err != nil || page.NextCursor != query.Cursor || len(page.Servers) != 1 || page.Servers[0].Name != name {
		t.Fatalf("typed registry search lost its query: %+v, %v", page, err)
	}
	history, err := sdk.MCPRegistryVersions(ctx, mcpmodel.RegistryServer{Name: name})
	if err != nil || len(history.Servers) != 1 || history.Servers[0].Version != "1.0.0" || history.Servers[0].Name != name {
		t.Fatalf("typed registry history: %+v, %v", history, err)
	}
	latest := callWorkflowCapability[mcpmodel.RegistryRecord](t, ctx, session, "dockpipe.mcp.registry.show", mcpmodel.RegistryVersion{Name: name})
	if latest.Name != name || latest.Version != "latest" {
		t.Fatalf("MCP registry latest did not reach the registry reader: %+v", latest)
	}
	exact, err := sdk.MCPRegistryVersion(ctx, mcpmodel.RegistryVersion{Name: name, Version: "1.0.0"})
	if err != nil || exact.Name != name || exact.Version != "1.0.0" {
		t.Fatalf("typed registry version: %+v, %v", exact, err)
	}
}
