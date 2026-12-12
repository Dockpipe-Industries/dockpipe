package application

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure"
)

func TestWorkerBindingHandoff(t *testing.T) {
	selection := &secretenv.Selection{Environment: "dev", Bindings: []string{"TOKEN"}}
	const synthetic = "synthetic\nmultiline"
	for _, test := range []struct {
		name      string
		selection *secretenv.Selection
		values    map[string]string
		reject    bool
	}{
		{"YAML", selection, map[string]string{"TOKEN": synthetic}, false},
		{"CLI", nil, map[string]string{"TOKEN": synthetic}, false},
		{"missing", selection, map[string]string{"OTHER": synthetic}, true},
		{"expanded", selection, map[string]string{"TOKEN": synthetic, "OTHER": synthetic}, true},
		{"empty", nil, nil, true},
		{"invalid", nil, map[string]string{"TOKEN": "invalid\x00"}, true},
		{"oversized", nil, map[string]string{"TOKEN": strings.Repeat("x", secretenv.MaxBytes)}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			payload, err := json.Marshal(secretenv.Response{Schema: secretenv.Schema, Values: test.values})
			if err != nil {
				t.Fatal(err)
			}

			wf := &domain.Workflow{Vault: "environment", ForwardSecrets: test.selection}
			env := map[string]string{"TOKEN": "original", "DOCKPIPE_REMOTE_BINDINGS": "stdin"}
			err = mergeWorkerBindings(env, wf, bytes.NewReader(payload))
			if test.reject {
				if err == nil || env["TOKEN"] != "original" || len(env) != 2 || strings.Contains(err.Error(), synthetic) {
					t.Fatal("invalid response was accepted, partially applied or disclosed")
				}
				return
			}

			if err != nil || len(env) != 1 || env["TOKEN"] != synthetic {
				t.Fatal("worker binding was not isolated to the requested environment")
			}
		})
	}
}

func TestWorkflowCannotEnableWorkerBindingHandoff(t *testing.T) {
	t.Setenv("DOCKPIPE_REMOTE_WORKER", "")
	t.Setenv("DOCKPIPE_REMOTE_BINDINGS", "stdin")
	wf := &domain.Workflow{Vault: "environment"}
	env := map[string]string{"DOCKPIPE_REMOTE_WORKER": "1"}
	if mergeOpInjectFromProjectIfEnabled(env, nil, "", "", wf) == nil {
		t.Fatal("workflow variables enabled a worker handoff")
	}
}

func TestForwardSecretsRejectUnsupportedExecutionBeforeWorkspace(t *testing.T) {
	withRunSeams(t)
	t.Setenv("DOCKPIPE_REMOTE_WORKER", "")
	root := t.TempDir()
	repoRootAppFn = func() (string, error) { return root, nil }
	const source = `name: demo
vault: environment
forward_secrets: {environment: dev, bindings: [TOKEN]}
workspace: {mode: managed, storage: volume}
steps:
  - kind: host
    run: verify.sh
`
	path := filepath.Join(root, "config.yml")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}

	err := Run([]string{"--workdir", root, "--workflow-file", path, "--no-op-inject"}, nil)
	if err == nil || !strings.Contains(err.Error(), "forward_secrets requires an authorized remote worker") {
		t.Fatalf("local run passed forwarding preflight or failed elsewhere: %v", err)
	}

	_, _, err = infrastructure.CaptureWorkspaceWorkflowBundle(root, "config.yml", infrastructure.WorkspaceDeliverySelection{})
	if err == nil || !strings.Contains(err.Error(), "forward_secrets requires an approved remote submit") {
		t.Fatalf("workspace offered an unsupported forwarding operation: %v", err)
	}
}
