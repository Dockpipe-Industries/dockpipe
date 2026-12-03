package remote

import (
	"fmt"
	"slices"
)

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
