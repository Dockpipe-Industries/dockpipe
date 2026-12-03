package infrastructure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dockpipe/src/lib/infrastructure/packagebuild"
)

func TestLoadWorkflowRevisionBindsArchiveImportsAndManifest(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "fixture.tar.gz")
	locator := FormatTarWorkflowURI(archive, "workflows/fixture/config.yml")
	source := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	build := func() string {
		t.Helper()
		if _, err := packagebuild.WriteDirTarGzWithPrefix(source, archive, "workflows/fixture"); err != nil {
			t.Fatal(err)
		}
		workflow, digest, err := LoadWorkflowRevision(locator, root)
		if err != nil || workflow.Name != "fixture" || len(workflow.Steps) != 1 || len(digest) != 64 {
			t.Fatalf("reviewed archive workflow: %+v %q %v", workflow, digest, err)
		}
		return digest
	}

	write("config.yml", "name: fixture\nimports: [steps.yml]\n")
	write("steps.yml", "steps: [{kind: host, cmd: 'printf fixture'}]\n")
	write("package.yml", "schema: 1\nkind: workflow\nname: fixture\nversion: 1.0.0\n")
	first := build()
	if again := build(); again != first {
		t.Fatal("unchanged archive sources did not produce a stable digest")
	}
	write("steps.yml", "steps: [{kind: host, cmd: 'printf changed'}]\n")
	second := build()
	if second == first {
		t.Fatal("changed archive import did not change the review digest")
	}
	write("package.yml", "schema: 1\nkind: workflow\nname: fixture\nversion: 1.0.1\n")
	if third := build(); third == second {
		t.Fatal("changed package manifest did not change the review digest")
	}
}

func TestLoadWorkflowRevisionRejectsImportOutsideWorkspace(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "external.yml"), []byte("name: external\nsteps: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(workspace, "config.yml")
	if err := os.WriteFile(config, []byte("name: fixture\nimports: [../external.yml]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadWorkflowRevision(config, workspace); err == nil || !strings.Contains(err.Error(), "outside its reviewed source root") {
		t.Fatalf("out-of-workspace import was accepted: %v", err)
	}
}
