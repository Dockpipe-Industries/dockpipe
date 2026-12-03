//go:build linux

package application

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The same fixture runs from the regular Go test suite and can be run against a
// standalone PipeServe candidate during TASK-060.
func TestMCPWorkflowWireContract(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is required for the portable MCP wire fixture")
	}

	t.Setenv("DOCKPIPE_MCP_TOKEN", "fixture-wire-contract-caller-000000000")
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-wire-contract-operator-0000000")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	workspace := t.TempDir()
	capabilities := writeMCPParityCapabilitiesFixture(t, workspace)
	endpoint, _ := startWorkflowMCPTestServer(t, ctx,
		"--workdir", workspace, "--allow-submitted-workflows", "--allow-cli-invocations", "--capabilities-file", capabilities)
	fixture := filepath.Join("..", "..", "..", "workflows", "ci", "core", "assets", "scripts", "mcp_contract.py")

	for _, mode := range []struct {
		name   string
		option []string
	}{
		{name: "workflow"},
		{name: "artifact_pages", option: []string{"--exercise-large-payloads"}},
		{name: "preview_bounded", option: []string{"--preview-bounds"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			args := append([]string{fixture, endpoint, "--require-discovery-pagination"}, mode.option...)
			output, err := exec.CommandContext(ctx, python, args...).CombinedOutput()
			if err != nil {
				t.Fatalf("portable MCP wire contract failed: %v\n%s", err, output)
			}
			var receipt struct {
				DiscoveredTools int `json:"discovered_tools"`
				DiscoveryPages  int `json:"discovery_pages"`
				Operations      []struct {
					RequestBytes  int `json:"request_body_bytes"`
					ResponseBytes int `json:"response_body_bytes"`
				} `json:"operations"`
			}
			if err := json.Unmarshal(output, &receipt); err != nil {
				t.Fatalf("wire fixture returned an invalid receipt: %v", err)
			}
			var maxRequest, maxResponse int
			for _, operation := range receipt.Operations {
				maxRequest = max(maxRequest, operation.RequestBytes)
				maxResponse = max(maxResponse, operation.ResponseBytes)
			}
			t.Logf("tools=%d discovery_pages=%d max_request_bytes=%d max_response_bytes=%d",
				receipt.DiscoveredTools, receipt.DiscoveryPages, maxRequest, maxResponse)
		})
	}
}
