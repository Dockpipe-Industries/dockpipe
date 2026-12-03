package remote

import (
	"fmt"
	"path"
	"slices"
	"strings"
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
func ValidatePackageDependencyClosure(name string, depends []string, delivered map[string][]string) error {
	pending := slices.Clone(depends)
	seen := make(map[string]bool, len(delivered))
	for len(pending) != 0 {
		dependency := pending[0]
		pending = pending[1:]
		if seen[dependency] {
			continue
		}
		children, exists := delivered[dependency]
		if !exists || dependency == name {
			return fmt.Errorf("select an exact archive for declared dependency %q", dependency)
		}
		seen[dependency] = true
		pending = append(pending, children...)
	}
	if len(seen) != len(delivered) {
		return fmt.Errorf("dependency selections include a package outside the declared closure")
	}
	return nil
}
