package clonecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dockpipe/src/lib/infrastructure/packagebuild"
)

func TestReviewedClonePublishesAndPreservesAnOccupiedDestination(t *testing.T) {
	global := t.TempDir()
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", global)
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())

	source := t.TempDir()
	const manifest = "kind: workflow\nname: fixture\nversion: 1.0.0\nallow_clone: true\n"
	if err := os.WriteFile(filepath.Join(source, "package.yml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "config.yml"), []byte("name: fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(global, "packages", "workflows", "dockpipe-workflow-fixture-1.0.0.tar.gz")
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	digest, err := packagebuild.WriteDirTarGzWithPrefix(source, archive, "workflows/fixture")
	if err != nil {
		t.Fatal(err)
	}

	workspace := t.TempDir()
	args := []string{"--archive", archive, "--entry", "workflows/fixture/config.yml",
		"--expected-sha256", digest, "--workdir", workspace, "--name", "reviewed"}
	if err := RunReviewed(args); err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(workspace, "workflows", "reviewed", "config.yml")
	const edited = "keep my edited workflow"
	if err := os.WriteFile(destination, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RunReviewed(args); err == nil || !strings.Contains(err.Error(), "destination exists") {
		t.Fatalf("expected an occupied destination error, got %v", err)
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != edited {
		t.Fatalf("expected the workspace edit to survive: %q, %v", data, err)
	}
}
