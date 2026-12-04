package application

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowCapabilityConfigurationRequiresOperatorLocationForAuthority(t *testing.T) {
	workspace := t.TempDir()
	for _, test := range []struct {
		name          string
		config        string
		workspaceRead bool
	}{
		{name: "empty", config: `{}`, workspaceRead: true},
		{name: "local reads", config: `{"enable":["files.read","git.read","catalog","workflows.read","packages.read"]}`, workspaceRead: true},
		{name: "file writes", config: `{"enable":["files.read","files.write"]}`},
		{name: "repository writes", config: `{"enable":["git.read","git.write"]}`},
		{name: "workflow execution", config: `{"enable":["workflows.run"]}`},
		{name: "host inventory", config: `{"enable":["containers.read"]}`},
		{name: "remote access", config: `{"enable":["remote"]}`},
		{name: "command profiles", config: `{"enable":["commands"],"command_profiles":{"fixture":{"executable":"/bin/echo"}}}`},
		{name: "administrator fields without grants", config: `{"enable":["files.read"],"package_sources":{"fixture":"https://example.invalid"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, location := range []string{workspace, t.TempDir()} {
				path := filepath.Join(location, "capabilities.json")
				if err := os.WriteFile(path, []byte(test.config), 0o600); err != nil {
					t.Fatal(err)
				}

				_, err := loadWorkflowCapabilities(workspace, path)
				if location == workspace && !test.workspaceRead {
					if err == nil || !strings.Contains(err.Error(), "outside the served workspace") {
						t.Fatalf("workspace configuration was not denied: %v", err)
					}
				} else if err != nil {
					t.Fatalf("allowed configuration did not load: %v", err)
				}
			}
		})
	}
}

func TestWorkflowCapabilityConfigurationChecksResolvedLocation(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, "capabilities.json")
	if err := os.WriteFile(path, []byte(`{"enable":["files.write"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Skipf("filesystem alias creation is unavailable: %v", err)
	}

	_, err := loadWorkflowCapabilities(workspace, filepath.Join(alias, filepath.Base(path)))
	if err == nil || !strings.Contains(err.Error(), "outside the served workspace") {
		t.Fatalf("configuration reached through a workspace alias was not denied: %v", err)
	}
}

func TestWorkflowCapabilityConfigurationRejectsLinkedOperatorLocation(t *testing.T) {
	workspace := t.TempDir()
	operator := t.TempDir()
	path := filepath.Join(operator, "capabilities.json")
	if err := os.WriteFile(path, []byte(`{"enable":["files.write"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "operator")
	if err := os.Symlink(operator, alias); err != nil {
		t.Skipf("filesystem alias creation is unavailable: %v", err)
	}

	_, err := loadWorkflowCapabilities(workspace, filepath.Join(alias, filepath.Base(path)))
	if err == nil || !strings.Contains(err.Error(), "unlinked path") {
		t.Fatalf("capability configuration reached through a linked operator path was not denied: %v", err)
	}
}
