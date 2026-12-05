// Package treecopy owns byte-copying rules shared by application source materializers.
package treecopy

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Copy copies a directory tree using Dockpipe's normalized authored-file modes.
func Copy(src, dst string) error {
	return copyTree(context.Background(), src, func(relative string) error {
		return os.MkdirAll(filepath.Join(dst, relative), 0o755)
	}, func(source, relative string) error {
		data, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, relative), data, 0o644)
	})
}

// CopyIntoRoot copies an authored tree through an already pinned destination.
func CopyIntoRoot(ctx context.Context, src string, destination *os.Root) error {
	return copyTree(ctx, src, func(relative string) error {
		return destination.MkdirAll(relative, 0o755)
	}, func(source, relative string) error {
		input, err := os.Open(source)
		if err != nil {
			return err
		}
		defer input.Close()
		output, err := destination.OpenFile(relative, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, err = io.Copy(output, input)
		return errors.Join(err, output.Close())
	})
}

func copyTree(ctx context.Context, src string, mkdir func(string) error, write func(string, string) error) error {
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return mkdir(rel)
		}
		return write(path, rel)
	})
}
