package remotecmd

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
)

const previewProject = `{
  "secrets": {
    "environment": "development",
    "environments": {
      "development": {
        "resolver": "must-never-run",
        "bindings": {"TOKEN": "PRIVATE_REFERENCE", "OTHER": "OTHER_REFERENCE"}
      }
    }
  }
}`

const previewVault = "vault: environment\n"
const previewSelection = "forward_secrets: {environment: development, bindings: [TOKEN]}\n"

func TestForwardSecretsPreview(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "dockpipe.config.json"), []byte(previewProject), 0600); err != nil {
		t.Fatal(err)
	}

	selected := &secretenv.Selection{Environment: "development", Bindings: []string{"TOKEN"}}
	for _, test := range []struct {
		name   string
		source string
		cli    *secretenv.Selection
		want   *secretenv.Selection
		reject bool
	}{
		{name: "project defaults forward nothing", source: "name: ordinary"},
		{name: "worker local vault forwards nothing", source: previewVault},
		{name: "YAML", source: previewVault + previewSelection, want: selected},
		{name: "CLI", source: previewVault, cli: selected, want: selected},
		{name: "conflict", source: previewVault + previewSelection, cli: selected, reject: true},
		{name: "wrong mode", source: "vault: none", cli: selected, reject: true},
		{name: "missing binding", source: previewVault, cli: &secretenv.Selection{Environment: "development", Bindings: []string{"MISSING"}}, reject: true},
		{name: "unknown environment", source: previewVault, cli: &secretenv.Selection{Environment: "missing", Bindings: []string{"TOKEN"}}, reject: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			bundle := &contract.Bundle{
				WorkflowFile: "config.yml",
				Files: []contract.BundleFile{
					{Path: "other.yml", Data: []byte(previewVault + previewSelection)},
					{Path: "config.yml", Data: []byte(test.source)},
				},
			}

			got, err := previewForwarding(bundle, root, test.cli)
			if (err != nil) != test.reject || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("selection = %#v, error = %v", got, err)
			}
		})
	}
}

func TestForwardSecretsBlocksDeliveryBeforeBroker(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "dockpipe.config.json"), []byte(previewProject), 0600); err != nil {
		t.Fatal(err)
	}

	args := []string{"submit", "--node", "worker", "--id", "job", "--workdir", root,
		"--workflow-file", "config.yml", "--state", t.TempDir(), "--auth", "never"}
	for _, source := range []string{previewVault + previewSelection, previewVault} {
		if err := os.WriteFile(filepath.Join(root, "config.yml"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}

		command := args
		if source == previewVault {
			command = append(command, "--secret-environment", "development", "--forward-binding", "TOKEN")
		}
		err := Run(command, nil)
		if err == nil || !strings.Contains(err.Error(), "preview-only") {
			t.Fatalf("unexpected forwarding result: %v", err)
		}
	}

	err := Run([]string{"terminal", "--forward-binding", "TOKEN"}, nil)
	if err == nil || !strings.Contains(err.Error(), "requires remote submit") {
		t.Fatalf("interactive terminal accepted forwarding flags: %v", err)
	}
}
