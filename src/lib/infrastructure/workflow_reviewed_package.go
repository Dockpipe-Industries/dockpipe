package infrastructure

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure/packagebuild"
)

var ErrReviewedPackageChanged = errors.New("installed workflow archive changed since review; refresh before continuing")

// ValidReviewedPackageWorkflowEntry accepts workflow configs within a package.
func ValidReviewedPackageWorkflowEntry(entry string) bool {
	return len(entry) <= 2048 && validTarWorkflowMember(entry) &&
		strings.HasPrefix(entry, "workflows/") && path.Dir(entry) != "workflows" &&
		path.Base(entry) == "config.yml"
}

// WithReviewedUserPackageWorkflow verifies and materializes a private archive
// snapshot for the duration of use. The public package path and extraction
// cache are never used for the admitted workflow's config, imports, or assets.
func WithReviewedUserPackageWorkflow(ctx context.Context, archivePath, entry, expected string, use func(string, string, string, *domain.Workflow) error) error {
	if !ValidReviewedPackageWorkflowEntry(entry) {
		return errors.New("select a contained workflow config.yml entry")
	}
	return WithReviewedUserWorkflowArchive(ctx, archivePath, expected, func(extracted, digest string) error {
		config := filepath.Join(extracted, filepath.FromSlash(entry))
		// Imports must stay within the private package snapshot. Keep the
		// reviewed model from the confined parser for execution.
		workflow, _, err := LoadWorkflowRevision(config, extracted)
		if err != nil {
			return err
		}
		if err := domain.ValidateLoadedWorkflow(workflow); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return use(extracted, config, digest, workflow)
	})
}

// WithReviewedUserWorkflowArchive keeps a digest-verified private extraction
// available for the duration of use.
func WithReviewedUserWorkflowArchive(ctx context.Context, archivePath, expected string, use func(root, digest string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	temporary, err := os.MkdirTemp("", "dockpipe-reviewed-package-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)

	snapshot := filepath.Join(temporary, filepath.Base(archivePath))
	digest, err := snapshotUserPackageArchive(ctx, archivePath, snapshot, "workflow", maxReviewedPackageArchiveBytes)
	if err != nil {
		return err
	}
	if expected != "" && expected != digest {
		return ErrReviewedPackageChanged
	}

	extracted := filepath.Join(temporary, "package")
	if err := packagebuild.ExtractTarGzToDirContext(ctx, snapshot, extracted); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return use(extracted, digest)
}

func snapshotUserPackageArchive(ctx context.Context, source, snapshot, expectedKind string, limit int64) (digest string, err error) {
	err = withUserPackageArchiveFile(source, func(_ *os.Root, relative string, file *os.File) error {
		if expectedKind != "" && filepath.Dir(relative) != expectedKind+"s" {
			return errors.New("select a workflow archive in the installed user package store")
		}
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.Size() > limit {
			return errors.New("package archive exceeds the review size limit")
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}

		copyFile, err := os.OpenFile(snapshot, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		hash := sha256.New()
		reader := io.LimitReader(reviewedArchiveReader{ctx: ctx, file: file}, limit+1)
		size, copyErr := io.Copy(io.MultiWriter(copyFile, hash), reader)
		if err := errors.Join(copyErr, copyFile.Close()); err != nil {
			return err
		}
		if size > limit {
			return errors.New("package archive exceeds the review size limit")
		}

		digest = hex.EncodeToString(hash.Sum(nil))
		return nil
	})
	if err != nil {
		return "", err
	}
	file, err := os.Open(snapshot)
	if err != nil {
		return "", err
	}
	kind, inspectErr := validateUserPackageArchiveIdentityBounded(ctx, file, snapshot, limit)
	if err := errors.Join(inspectErr, file.Close()); err != nil {
		return "", err
	}
	if expectedKind != "" && kind != expectedKind {
		return "", errors.New("select an installed workflow archive")
	}
	return digest, nil
}

type reviewedArchiveReader struct {
	ctx  context.Context
	file *os.File
}

func (reader reviewedArchiveReader) Read(data []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.file.Read(data)
}
