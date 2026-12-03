package packagecompile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"dockpipe/src/lib/infrastructure/packagebuild"
)

func TestCombinedArchiveValidationFindsUnselectedManifestNames(t *testing.T) {
	repo, store := compiledArchiveTestStore(t)
	writeArchiveValidationWorkflow(t, store, "a-consumer", "a-consumer", "sample", "actual-provider")
	writeArchiveValidationWorkflow(t, store, "z-provider", "actual-provider", "", "")

	scope := map[string]bool{"a-consumer": true}
	known, dependencies, ok := inspectCompiledStore(store, nil, true, scope, nil)
	if !ok || !known["actual-provider"] || known["z-provider"] || len(dependencies) != 1 {
		t.Fatalf("combined collection: names %v, dependencies %v, usable %v", known, dependencies, ok)
	}
	if err := validateCompileOutputsScoped(repo, true, scope, nil); err != nil {
		t.Fatal(err)
	}
	if err := validateCompileOutputsScoped(repo, true, nil, nil); err == nil || !strings.Contains(err.Error(), "must set namespace") {
		t.Fatalf("full validation should reject the provider's missing namespace, got %v", err)
	}
}

func TestCombinedArchiveValidationPreservesDependencyErrorOrder(t *testing.T) {
	repo, store := compiledArchiveTestStore(t)
	writeArchiveValidationWorkflow(t, store, "a-consumer", "a-consumer", "sample", "needed")
	broken := filepath.Join(store, "workflows", "dockpipe-workflow-z-broken-0.1.0.tar.gz")
	if err := os.WriteFile(broken, []byte("incomplete gzip"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, ok := inspectCompiledStore(store, nil, true, nil, nil); ok {
		t.Fatal("combined scan accepted malformed input")
	}
	if err := validateCompileOutputsScoped(repo, true, nil, nil); err == nil ||
		!strings.Contains(err.Error(), `package "a-consumer" requires missing package "needed"`) {
		t.Fatalf("earlier dependency failure should take precedence, got %v", err)
	}

	writeArchiveValidationWorkflow(t, store, "z-provider", "needed", "sample", "")
	if err := validateCompileOutputsScoped(repo, true, nil, nil); err == nil ||
		!strings.Contains(err.Error(), filepath.Base(broken)) {
		t.Fatalf("expected the damaged archive after satisfying the dependency, got %v", err)
	}
}

func TestCombinedArchiveValidationBoundsDeferredMetadata(t *testing.T) {
	_, store := compiledArchiveTestStore(t)
	path := writeArchiveValidationWorkflow(t, store, "consumer", "consumer", "sample", "provider")
	var remaining atomic.Int64
	remaining.Store(1)

	inspection, err := inspectCompiledArchive("workflows", path, nil, true, true, &remaining)
	if !errors.Is(err, errDeferredDependencyBudget) || inspection.name != "" || len(inspection.dependencies.depends) != 0 {
		t.Fatalf("over-budget inspection returned result %+v and error %v", inspection, err)
	}
}

func compiledArchiveTestStore(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	store := filepath.Join(repo, "compiled")
	t.Setenv("DOCKPIPE_PACKAGES_ROOT", store)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	t.Setenv("DOCKPIPE_SYSTEM_ROOT", t.TempDir())
	if err := os.MkdirAll(filepath.Join(store, "workflows"), 0o700); err != nil {
		t.Fatal(err)
	}
	return repo, store
}

func writeArchiveValidationWorkflow(t *testing.T, store, archiveName, manifestName, namespace, dependency string) string {
	t.Helper()
	root := t.TempDir()
	manifest := "schema: 1\nkind: workflow\nversion: 0.1.0\nname: " + manifestName + "\n"
	if namespace != "" {
		manifest += "namespace: " + namespace + "\n"
	}
	if dependency != "" {
		manifest += "depends: [" + dependency + "]\n"
	}
	if err := os.WriteFile(filepath.Join(root, "package.yml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.yml"), []byte("name: "+archiveName+"\nsteps: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(store, "workflows", "dockpipe-workflow-"+archiveName+"-0.1.0.tar.gz")
	if _, err := packagebuild.WriteDirTarGzWithPrefix(root, path, "workflows/"+archiveName); err != nil {
		t.Fatal(err)
	}
	return path
}
