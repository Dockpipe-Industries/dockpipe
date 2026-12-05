package remote

import (
	"fmt"
	"path"
	"slices"
	"strings"

	packagemodel "dockpipe/src/lib/model/package"
)

// PackageWorkflowManifestPath returns the root package manifest for a bundle
// whose selected entry uses the installed workflow package layout.
func (b Bundle) PackageWorkflowManifestPath() string {
	if !b.selectsPackageWorkflow() {
		return ""
	}
	entry := strings.SplitN(b.WorkflowFile, "/", 3)
	return path.Join(entry[0], entry[1], "package.yml")
}

// HasPackageWorkflowManifest reports whether the selected package manifest is
// present in the signed files.
func (b Bundle) HasPackageWorkflowManifest() bool {
	manifest := b.PackageWorkflowManifestPath()
	return manifest != "" && slices.ContainsFunc(b.Files, func(file BundleFile) bool {
		return file.Path == manifest
	})
}

// ValidatePackageDependencyClosure requires one delivered package for every
// name reachable from the workflow's manifest, with no unrelated packages.
func ValidatePackageDependencyClosure(main *packagemodel.PackageManifest, delivered map[string]*packagemodel.PackageManifest) error {
	pending := []*packagemodel.PackageManifest{main}
	seen := map[string]bool{main.Name: true}
	for len(pending) != 0 {
		manifest := pending[0]
		pending = pending[1:]
		for _, resolver := range manifest.RequiresResolvers {
			selected := delivered[resolver]
			if selected == nil || selected.Kind != "resolver" {
				return fmt.Errorf("select an exact resolver archive for declared dependency %q", resolver)
			}
		}
		for _, dependencies := range [][]string{manifest.Depends, manifest.RequiresResolvers} {
			for _, name := range dependencies {
				dependency := delivered[name]
				if dependency == nil || dependency.Name != name || name == main.Name {
					return fmt.Errorf("select an exact archive for declared dependency %q", name)
				}
				if !seen[name] {
					seen[name] = true
					pending = append(pending, dependency)
				}
			}
		}
	}
	if len(seen)-1 != len(delivered) {
		return fmt.Errorf("dependency selections include a package outside the declared closure")
	}
	return nil
}
