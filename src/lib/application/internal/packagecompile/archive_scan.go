package packagecompile

import (
	"os"
	"strings"
)

// An archive may fall back to the legacy full-member decoder on a cache miss.
// Keep those allocations from overlapping within one validation pass.
func scanCompiledArchives(paths []string, inspect func(int, string) error) error {
	for index, path := range paths {
		if err := inspect(index, path); err != nil {
			return err
		}
	}
	return nil
}

func isRegularGzipArchive(path string) bool {
	if !strings.HasSuffix(path, ".tar.gz") {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
