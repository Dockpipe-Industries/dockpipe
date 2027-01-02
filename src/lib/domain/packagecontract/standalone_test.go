package packagecontract

import (
	"strings"
	"testing"

	model "dockpipe/src/lib/model/package"
)

func TestStandaloneContract(t *testing.T) {
	manifest := &PackageManifest{Name: "sample", Kind: "workflow"}
	if err := ValidatePackageManifest(manifest); err != nil {
		t.Fatalf("legacy workflow: %v", err)
	}

	entry := model.StandaloneEntry{Permissions: []string{"host-exec"}}
	spec := &model.StandaloneSpec{
		Schema:     1,
		Executable: "assets/app.exe",
		SHA256:     strings.Repeat("ab", 32),
		Entries:    map[string]model.StandaloneEntry{"open": entry},
	}
	manifest.Standalone = spec

	for _, surface := range []string{"", "cli", "native", "web", "wasm", "qt-results-v1"} {
		entry.Surface = model.StandaloneSurface(surface)
		spec.Entries["open"] = entry
		if err := ValidatePackageManifest(manifest); err != nil {
			t.Errorf("surface %q: %v", surface, err)
		}
	}

	entry.Surface = model.StandaloneSurface("unsupported")
	spec.Entries["open"] = entry
	if ValidatePackageManifest(manifest) == nil {
		t.Fatal("accepted unknown host surface")
	}

	entry.Surface = model.SurfaceCLI
	spec.Entries["open"] = entry

	for _, path := range []string{"../app", "assets/../app", "/assets/app", "assets/c:app", "assets\\app", "tools/app"} {
		spec.Executable = path
		if ValidatePackageManifest(manifest) == nil {
			t.Errorf("accepted invalid executable %q", path)
		}
	}

	spec.Executable = "assets/app"
	spec.Entries["open"] = model.StandaloneEntry{Permissions: []string{"read-project"}}
	if ValidatePackageManifest(manifest) == nil {
		t.Error("accepted entry without host-exec")
	}
}
