package packagecompile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestScanCompiledArchivesStopsDispatchAfterFailure(t *testing.T) {
	previous := runtime.GOMAXPROCS(maxCompiledArchiveReaders)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })

	paths := scanFixtureArchives(t, []string{"a.tar.gz", "b.tar.gz", "c.tar.gz", "d.tar.gz", "e.tar.gz"})
	started := make(chan int, len(paths))
	release := make(chan struct{})
	released := false
	t.Cleanup(func() {
		if !released {
			close(release)
		}
	})
	finished := make(chan error, 1)
	firstFailure := errors.New("first archive failure")
	laterFailure := errors.New("later archive failure")
	go func() {
		finished <- scanCompiledArchives(paths, func(index int, _ string) error {
			started <- index
			<-release
			if index == 0 {
				return firstFailure
			}
			return laterFailure
		})
	}()

	seen := make(map[int]bool)
	timeout := time.After(5 * time.Second)
	for range maxCompiledArchiveReaders {
		select {
		case index := <-started:
			if index >= maxCompiledArchiveReaders || seen[index] {
				t.Fatalf("unexpected archive %d in the first set of reads", index)
			}
			seen[index] = true
		case <-timeout:
			t.Fatal("the first readers did not start concurrently")
		}
	}
	close(release)
	released = true

	select {
	case err := <-finished:
		if !errors.Is(err, firstFailure) {
			t.Fatalf("got %v, want the first failure in input order", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("archive scan did not finish")
	}
	if len(started) != 0 {
		t.Fatal("archive scan started another read after the initial failures")
	}
}

func TestScanCompiledArchivesKeepsOtherInputsSerial(t *testing.T) {
	previous := runtime.GOMAXPROCS(maxCompiledArchiveReaders)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })

	for _, alternate := range []string{"second.tar.zst", "directory.tar.gz"} {
		t.Run(alternate, func(t *testing.T) {
			paths := scanFixtureArchives(t, []string{"first.tar.gz", alternate, "third.tar.gz"})
			if alternate == "directory.tar.gz" {
				if err := os.Remove(paths[1]); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(paths[1], 0o700); err != nil {
					t.Fatal(err)
				}
			}

			failure := errors.New("archive failed")
			started := make(chan int, len(paths))
			err := scanCompiledArchives(paths, func(index int, _ string) error {
				started <- index
				return failure
			})
			if !errors.Is(err, failure) {
				t.Fatalf("got %v, want %v", err, failure)
			}
			if len(started) != 1 || <-started != 0 {
				t.Fatal("the serial scan started work beyond the first failure")
			}
		})
	}
}

func scanFixtureArchives(t *testing.T, names []string) []string {
	t.Helper()
	root := t.TempDir()
	paths := make([]string, 0, len(names))
	for _, name := range names {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}
