package packagecompile

import (
	"os"
	"runtime"
	"strings"
	"sync"
)

const maxCompiledArchiveReaders = 4

type archiveScanFailure struct {
	index int
	err   error
}

// scanCompiledArchives bounds concurrent metadata reads during name discovery
// and validation. These operations only read the archives and shared metadata.
func scanCompiledArchives(paths []string, inspect func(int, string) error) error {
	workers := min(maxCompiledArchiveReaders, runtime.GOMAXPROCS(0), len(paths))
	// Gzip decodes inline with a bounded metadata cache per archive. Keep
	// other codecs serial because configured providers may stage archives or
	// launch external processes with their own independent resource limits.
	// Non-regular inputs keep their existing read and failure ordering.
	for _, path := range paths {
		if !isRegularGzipArchive(path) {
			workers = 1
			break
		}
	}
	if workers <= 1 {
		for index, path := range paths {
			if err := inspect(index, path); err != nil {
				return err
			}
		}
		return nil
	}

	work := make(chan int)
	failures := make(chan archiveScanFailure, workers)
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			for index := range work {
				if err := inspect(index, paths[index]); err != nil {
					failures <- archiveScanFailure{index: index, err: err}
					return
				}
			}
		})
	}

	first := archiveScanFailure{index: len(paths)}
dispatch:
	for index := range paths {
		select {
		case first = <-failures:
			break dispatch
		default:
		}
		select {
		case first = <-failures:
			break dispatch
		case work <- index:
		}
	}

	// Finish in-flight reads and report the earliest failure in input order.
	close(work)
	group.Wait()
	close(failures)
	for failure := range failures {
		if failure.index < first.index {
			first = failure
		}
	}
	return first.err
}

func isRegularGzipArchive(path string) bool {
	if !strings.HasSuffix(path, ".tar.gz") {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
