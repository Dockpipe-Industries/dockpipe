package packagecompile

import (
	"errors"
	"testing"
)

func TestScanCompiledArchivesStopsAtFirstFailure(t *testing.T) {
	firstFailure := errors.New("first archive failure")
	paths := []string{"first.tar.gz", "second.tar.gz"}
	var started []string

	err := scanCompiledArchives(paths, func(_ int, path string) error {
		started = append(started, path)
		return firstFailure
	})

	if !errors.Is(err, firstFailure) {
		t.Fatalf("got %v, want %v", err, firstFailure)
	}
	if len(started) != 1 || started[0] != paths[0] {
		t.Fatalf("started archives beyond the first failure: %v", started)
	}
}
