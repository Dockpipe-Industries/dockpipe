package application

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWorkflowCapabilityConfigurationRejectsNull(t *testing.T) {
	workspace := canonicalCapabilityTestDirectory(t)
	path := filepath.Join(workspace, "capabilities.json")
	if err := os.WriteFile(path, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := loadWorkflowCapabilities(workspace, path); err == nil {
		t.Fatal("accepted null capability configuration")
	}
}

func TestWorkflowCapabilityConfigurationRequiresOperatorLocationForAuthority(t *testing.T) {
	workspace := canonicalCapabilityTestDirectory(t)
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
			for _, location := range []string{workspace, canonicalCapabilityTestDirectory(t)} {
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
	workspace := canonicalCapabilityTestDirectory(t)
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
	workspace := canonicalCapabilityTestDirectory(t)
	operator := canonicalCapabilityTestDirectory(t)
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

func TestWorkflowStateLocationRejectsWorkspaceDescendants(t *testing.T) {
	root := canonicalCapabilityTestDirectory(t)
	workspace := filepath.Join(root, "workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{workspace, filepath.Join(workspace, "new-state")} {
		if _, err := resolveStateOutsideWorkspace(workspace, path); err == nil {
			t.Fatalf("accepted a state path inside the workspace: %s", path)
		}
	}
	sibling := filepath.Join(root, "workspace-state", "new-state")
	if path, err := resolveStateOutsideWorkspace(workspace, sibling); err != nil || path != sibling {
		t.Fatalf("did not accept a state path outside the workspace: %q, %v", path, err)
	}
}

func TestWorkflowStateLocationAcceptsSeparateWindowsVolume(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("separate drive letters are a Windows path property")
	}

	directory := canonicalCapabilityTestDirectory(t)
	otherDrive := `C:\`
	if strings.EqualFold(filepath.VolumeName(directory), "C:") {
		otherDrive = `D:\`
	}
	// The listener supplies its already-resolved workspace. The helper
	// only needs to look up existing ancestors of the proposed state path.
	workspace := filepath.Join(otherDrive, "workspace")
	state := filepath.Join(directory, "state")
	if path, err := resolveStateOutsideWorkspace(workspace, state); err != nil || path != state {
		t.Fatalf("did not accept a state path on a separate volume: %q, %v", path, err)
	}
}

func TestWorkflowStateLocationRejectsWindowsDeviceNamespace(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("device namespaces are a Windows path property")
	}

	const workspace = `C:\workspace`
	const descendant = `C:\workspace\state`
	const extended = `\\?\`

	for _, test := range []struct {
		workspace string
		state     string
	}{
		{workspace, extended + descendant},
		{extended + workspace, descendant},
		{extended + workspace, extended + descendant},
		{workspace, `\\.\` + descendant},
		{workspace, `\??\` + descendant},
	} {
		if _, err := resolveStateOutsideWorkspace(test.workspace, test.state); err == nil ||
			!strings.Contains(err.Error(), "device namespace") {
			t.Errorf("device path was not rejected: workspace %q, state %q, error %v", test.workspace, test.state, err)
		}
	}
}

func TestWorkflowCapabilityConfigurationRejectsWindowsDeviceNamespace(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("device namespaces are a Windows path property")
	}

	const workspace = `C:\workspace`
	const config = `C:\workspace\capabilities.json`
	const extended = `\\?\`

	for _, test := range []struct {
		workspace string
		config    string
	}{
		{workspace, extended + config},
		{extended + workspace, config},
	} {
		if _, err := loadWorkflowCapabilities(test.workspace, test.config); err == nil ||
			!strings.Contains(err.Error(), "device namespace") {
			t.Errorf("device path was not rejected: workspace %q, config %q, error %v", test.workspace, test.config, err)
		}
	}
}

func canonicalCapabilityTestDirectory(t *testing.T) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return directory
}
