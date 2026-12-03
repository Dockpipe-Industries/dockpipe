//go:build linux

package application

import (
	"context"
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
	endpoint, _ := startWorkflowMCPTestServer(t, ctx,
		"--workdir", t.TempDir(), "--allow-submitted-workflows")
	fixture := filepath.Join("..", "..", "..", "workflows", "ci", "core", "assets", "scripts", "mcp_contract.py")

	for _, mode := range []struct {
		name   string
		option []string
	}{
		{name: "workflow"},
		{name: "artifact_pages", option: []string{"--exercise-large-payloads"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			args := append([]string{fixture, endpoint}, mode.option...)
			output, err := exec.CommandContext(ctx, python, args...).CombinedOutput()
			if err != nil {
				t.Fatalf("portable MCP wire contract failed: %v\n%s", err, output)
			}
		})
	}
}
