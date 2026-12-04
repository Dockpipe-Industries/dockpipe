package application

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

var errWorkflowTestScanLimit = errors.New("workflow test discovery exceeded the workspace scan limit")

func (discovery *workflowTestDiscovery) scanBounded(ctx context.Context, filesystem fs.FS, start string, visit fs.WalkDirFunc) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if discovery.visited >= discovery.visitLimit {
		return errWorkflowTestScanLimit
	}
	info, err := fs.Stat(filesystem, start)
	if err != nil {
		return err
	}
	discovery.visited++

	type scanEntry struct {
		name  string
		entry fs.DirEntry
	}
	pending := []scanEntry{{name: start, entry: fs.FileInfoToDirEntry(info)}}
	for len(pending) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}

		last := len(pending) - 1
		current := pending[last]
		pending[last] = scanEntry{}
		pending = pending[:last]

		if current.entry.IsDir() && strings.EqualFold(current.entry.Name(), ".git") {
			continue
		}
		if err := visit(current.name, current.entry, nil); err != nil {
			return err
		}
		if !current.entry.IsDir() {
			continue
		}

		children, err := discovery.readBoundedDirectory(ctx, filesystem, current.name)
		if err != nil {
			return err
		}
		// Visit the same first candidate for duplicate names as fs.WalkDir.
		for _, entry := range slices.Backward(children) {
			pending = append(pending, scanEntry{name: path.Join(current.name, entry.Name()), entry: entry})
		}
	}
	return nil
}

func (discovery *workflowTestDiscovery) readBoundedDirectory(ctx context.Context, filesystem fs.FS, name string) ([]fs.DirEntry, error) {
	directory, err := filesystem.Open(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()

	reader, ok := directory.(fs.ReadDirFile)
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}

	// Read at most one entry past the remaining budget. Charge entries when
	// read so the same budget also bounds the stack of pending visits.
	const batchSize = 256
	var children []fs.DirEntry
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		remaining := discovery.visitLimit - discovery.visited
		batch, err := reader.ReadDir(min(batchSize, remaining+1))
		if len(batch) > remaining {
			return nil, errWorkflowTestScanLimit
		}
		discovery.visited += len(batch)
		children = append(children, batch...)

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(children, func(left, right fs.DirEntry) int {
		return strings.Compare(left.Name(), right.Name())
	})
	return children, nil
}
