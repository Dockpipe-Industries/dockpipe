package infrastructure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestCaptureWorkspaceDeliveryRejectsUnstageablePaths(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.yml")
	source := []byte("name: reviewed\nsteps:\n  - kind: host\n    cmd: echo reviewed\n")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "store"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "store", "data.csv"), []byte("support data"), 0o600); err != nil {
		t.Fatal(err)
	}
	selection := WorkspaceDeliverySelection{Files: []contract.BundleFileSelection{{Path: "store/data.csv"}}}
	if _, _, err := CaptureWorkspaceWorkflowBundle(root, "config.yml", selection); err == nil || !strings.Contains(err.Error(), "store/data.csv") {
		t.Fatalf("invalid store layout was not reported: %v", err)
	}

	source = append([]byte("imports: ['parts\\steps.yml']\n"), source...)
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CaptureWorkspaceWorkflowBundle(root, "config.yml", WorkspaceDeliverySelection{}); err == nil || !strings.Contains(err.Error(), "portable forward-slash path") {
		t.Fatalf("nonportable import was not reported: %v", err)
	}
}

func TestCaptureWorkspaceDeliveryDoesNotFollowLinks(t *testing.T) {
	root := t.TempDir()
	content := []byte("name: reviewed\nsteps:\n  - kind: host\n    cmd: echo reviewed\n")
	if err := os.WriteFile(filepath.Join(root, "config.yml"), content, 0o600); err != nil {
		t.Fatal(err)
	}

	source := filepath.Join(root, "example.txt")
	if err := os.WriteFile(source, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, filepath.Join(root, "support.txt")); err != nil {
		t.Skipf("cannot create symbolic link in fixture: %v", err)
	}

	selection := WorkspaceDeliverySelection{Files: []contract.BundleFileSelection{{Path: "support.txt"}}}
	if _, _, err := CaptureWorkspaceWorkflowBundle(root, "config.yml", selection); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("symbolic link was not rejected: %v", err)
	}
}
