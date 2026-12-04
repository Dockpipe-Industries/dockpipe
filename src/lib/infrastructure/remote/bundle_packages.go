package remote

import (
	"strings"

	contract "dockpipe/src/lib/domain/remote"
)

func validateBundlePackages(bundle contract.Bundle) error {
	return bundle.ValidatePackages()
}

func safePackageName(name string) bool {
	return len(name) <= 128 && contract.SafeBundlePath(name) && !strings.Contains(name, "/")
}
