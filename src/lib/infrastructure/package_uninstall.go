package infrastructure

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/infrastructure/archivecodec"
	"dockpipe/src/lib/infrastructure/packagebuild"
)

// userPackageArchivePath confines removal to individual optional-package archives.
// Project trees, installer-owned stores, core, state, and caches are never removed.
func userPackageArchivePath(store, filename string) (string, error) {
	root, err := filepath.EvalSymlinks(store)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(filename) {
		return "", fmt.Errorf("package path must be absolute")
	}
	archive, err := os.Lstat(filename)
	if err != nil {
		return "", err
	}
	if !archive.Mode().IsRegular() {
		return "", fmt.Errorf("package must be a regular archive, not a directory or symbolic link")
	}
	category, err := os.Lstat(filepath.Dir(filename))
	if err != nil {
		return "", err
	}
	if !category.IsDir() {
		return "", fmt.Errorf("package category must be a directory, not a symbolic link")
	}
	// Canonicalize both sides: Windows can spell the same ancestor using either
	// its short (8.3) name or its long name. Direct links were rejected above.
	canonical, err := filepath.EvalSymlinks(filename)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, canonical)
	if err != nil {
		return "", err
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if len(parts) != 2 || (parts[0] != "workflows" && parts[0] != "resolvers") {
		return "", fmt.Errorf("only optional package archives in the user store can be uninstalled")
	}
	kind := strings.TrimSuffix(parts[0], "s")
	if !packagebuild.IsPackageArchivePath(parts[1], kind) {
		return "", fmt.Errorf("not a compiled package archive")
	}
	return relative, nil
}

// UninstallUserPackage removes one archive, retaining all package data and settings.
func UninstallUserPackage(filename string) error {
	return uninstallUserPackage(filename, "", false)
}

// ReviewUserPackageRemoval validates an optional archive and returns the digest
// that an approval must bind before the archive can be removed.
func ReviewUserPackageRemoval(filename string) (string, error) {
	var digest string
	err := withUserPackageArchive(filename, func(_ *os.Root, _ string, file *os.File) error {
		var err error
		digest, err = packageRemovalDigest(file)
		return err
	})
	return digest, err
}

func UninstallReviewedUserPackage(filename, expectedDigest string) error {
	digest, err := hex.DecodeString(expectedDigest)
	if err != nil || len(digest) != sha256.Size || expectedDigest != strings.ToLower(expectedDigest) {
		return fmt.Errorf("expected a lowercase SHA-256 digest")
	}
	return uninstallUserPackage(filename, expectedDigest, true)
}

func uninstallUserPackage(filename, expectedDigest string, reviewed bool) error {
	return withUserPackageArchive(filename, func(root *os.Root, relative string, file *os.File) error {
		opened, err := file.Stat()
		if err != nil {
			return err
		}
		if reviewed {
			digest, err := packageRemovalDigest(file)
			if err != nil {
				return err
			}
			if digest != expectedDigest {
				return fmt.Errorf("package archive changed since review")
			}
		}
		current, err := root.Lstat(relative)
		if err != nil {
			return err
		}
		if !os.SameFile(opened, current) || (reviewed && (opened.Size() != current.Size() || !opened.ModTime().Equal(current.ModTime()))) {
			return fmt.Errorf("package archive changed during removal")
		}
		if err := file.Close(); err != nil {
			return err
		}
		return root.Remove(relative)
	})
}

const maxReviewedPackageArchiveBytes = 2 << 30

func packageRemovalDigest(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, maxReviewedPackageArchiveBytes+1))
	if err != nil {
		return "", err
	}
	if size > maxReviewedPackageArchiveBytes {
		return "", fmt.Errorf("package archive exceeds the review size limit")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func withUserPackageArchive(filename string, use func(*os.Root, string, *os.File) error) error {
	return withUserPackageArchiveFile(filename, func(root *os.Root, relative string, file *os.File) error {
		if _, err := validateUserPackageArchiveIdentity(file, filename); err != nil {
			return err
		}
		return use(root, relative, file)
	})
}

func withUserPackageArchiveFile(filename string, use func(*os.Root, string, *os.File) error) error {
	store, err := GlobalPackagesRoot()
	if err != nil {
		return err
	}
	relative, err := userPackageArchivePath(store, filename)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(store)
	if err != nil {
		return err
	}
	defer root.Close()
	directory, err := root.Lstat(filepath.Dir(relative))
	if err != nil {
		return err
	}
	if !directory.IsDir() {
		return fmt.Errorf("package category must be a directory, not a symbolic link")
	}
	info, err := root.Lstat(relative)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("package must be a regular archive, not a directory or symbolic link")
	}
	file, err := root.Open(relative)
	if err != nil {
		return err
	}
	defer file.Close()
	return use(root, relative, file)
}

func validateUserPackageArchiveIdentity(reader io.Reader, filename string) (string, error) {
	return validateUserPackageArchiveIdentityBounded(context.Background(), reader, filename, maxReviewedPackageArchiveBytes)
}

func validateUserPackageArchiveIdentityBounded(ctx context.Context, reader io.Reader, filename string, limit int64) (string, error) {
	manifest, err := inventoryArchiveManifestReaderBounded(ctx, reader, filename, limit)
	if err != nil {
		return "", err
	}
	if manifest.Kind != "workflow" && manifest.Kind != "resolver" {
		return "", fmt.Errorf("core packages cannot be uninstalled")
	}
	stem, ok := archivecodec.StripExtension(filepath.Base(filename))
	expectedStem := "dockpipe-" + manifest.Kind + "-" + packagebuild.SafeTarballToken(manifest.Name) + "-" + manifest.Version
	if !ok || stem != expectedStem {
		return "", fmt.Errorf("package identity does not match its archive path")
	}
	return manifest.Kind, nil
}
