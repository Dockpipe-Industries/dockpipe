//go:build linux

package application

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestMCPTerminalRecoveryOperatorHandoff(t *testing.T) {
	const token = "fixture-terminal-recovery-caller-000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", token)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-terminal-recovery-operator-0000")
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	workspace := t.TempDir()
	state := filepath.Join(t.TempDir(), "terminal-state")
	configPath := filepath.Join(t.TempDir(), "capabilities.json")
	config := mcpCapabilityConfig{
		Enable: []string{"terminal"}, LocalTerminalState: state,
		LocalTerminal: &remote.TerminalProfile{Executable: "/bin/sh", Args: []string{"-i"}},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint, shutdown := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace,
		"--allow-submitted-workflows", "--allow-cli-invocations", "--capabilities-file", configPath)
	sdk := api.NewClient(endpoint, token, nil)
	catalog, err := sdk.TerminalCatalog(ctx)
	if err != nil || len(catalog) != 1 {
		t.Fatalf("could not identify the original embedded worker: %+v, %v", catalog, err)
	}
	args := []string{"--workdir", workspace, "--capabilities-file", configPath}
	run := func(mode string, values ...string) ([]byte, error) {
		t.Helper()
		var out bytes.Buffer
		arguments := append([]string{"terminal-recovery", mode}, args...)
		err := runMCP(ctx, append(arguments, values...), &out, nil)
		return out.Bytes(), err
	}
	if _, err := run("list"); err == nil {
		t.Fatal("operator recovery acquired the state of a running listener")
	}
	prepared, err := sdk.PrepareCommand(ctx, api.CommandRequest{
		Arguments: append([]string{"mcp", "terminal-recovery", "list"}, args...),
	})
	if err != nil || prepared.RevisionID != "" || len(prepared.Diagnostics) != 1 {
		t.Fatalf("agent command route accepted the operator recovery request: %+v, %v", prepared, err)
	}
	shutdown()

	directory := filepath.Join(state, "worker", "container-terminals")
	verified := contract.TerminalReference{Schema: contract.TerminalVersion, ID: strings.Repeat("a", 64),
		Target: catalog[0].Target, Epoch: catalog[0].Epoch}
	unknown := verified
	unknown.ID = strings.Repeat("b", 64)
	closed := verified
	closed.ID = strings.Repeat("6", 64)
	resource := infrastructure.DockerExecReceipt{
		ContainerLifecycleReceipt: infrastructure.ContainerLifecycleReceipt{
			Container: strings.Repeat("c", 64), Provider: strings.Repeat("d", 64),
		},
		Phase: "planned",
	}
	writeReceipt := func(reference contract.TerminalReference, resource infrastructure.DockerExecReceipt) {
		t.Helper()
		receipt := map[string]any{
			"schema": "dockpipe.container-terminal-receipt/v1", "reference": reference, "resource": resource,
			"client_stopped": false, "uncertain": true, "reconciled": false,
		}
		if err := remote.WritePrivate(filepath.Join(directory, reference.ID+".json"), receipt); err != nil {
			t.Fatal(err)
		}
	}
	writeReceipt(verified, resource)
	resource.Phase = "start-requested"
	resource.Daemon, resource.ExecID = strings.Repeat("e", 64), strings.Repeat("f", 64)
	writeReceipt(unknown, resource)
	resource.Phase, resource.Completed = "closed", true
	writeReceipt(closed, resource)
	list := func() []remote.LocalTerminalRecoveryReceipt {
		t.Helper()
		raw, err := run("list")
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(resource.ExecID)) || bytes.Contains(raw, []byte(resource.Daemon)) {
			t.Fatal("operator list exposed private provider or exec details")
		}
		var receipts []remote.LocalTerminalRecoveryReceipt
		if err := json.Unmarshal(raw, &receipts); err != nil {
			t.Fatal(err)
		}
		return receipts
	}
	pending := list()
	if len(pending) != 3 || pending[0].Reference != closed || pending[1].Reference != verified || pending[2].Reference != unknown {
		t.Fatalf("operator list did not retain the exact references: %+v", pending)
	}
	if _, err := run("reconcile", "--receipt", verified.ID, "--expected-sha256", strings.Repeat("0", 64)); err == nil {
		t.Fatal("operator reconciliation accepted a different digest")
	}
	if _, err := run("reconcile", "--receipt", unknown.ID, "--expected-sha256", pending[2].SHA256); err == nil {
		t.Fatal("uncertain Docker exec start was treated as closed")
	}
	for range 2 {
		raw, err := run("reconcile", "--receipt", verified.ID, "--expected-sha256", pending[1].SHA256)
		if err != nil || !bytes.Contains(raw, []byte(`"reconciled":true`)) {
			t.Fatalf("pre-attach receipt did not reconcile idempotently: %s, %v", raw, err)
		}
		raw, err = run("reconcile", "--receipt", closed.ID, "--expected-sha256", pending[0].SHA256)
		if err != nil || !bytes.Contains(raw, []byte(`"reconciled":true`)) {
			t.Fatalf("closed receipt did not reconcile idempotently: %s, %v", raw, err)
		}
	}
	retained := list()
	if len(retained) != 1 || retained[0] != pending[2] {
		t.Fatalf("operator reconciliation removed or changed an uncertain receipt: %+v", retained)
	}
}
