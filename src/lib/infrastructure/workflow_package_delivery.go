package infrastructure

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
)

// CaptureReviewedPackageDelivery retains an extracted package as a signed
// workflow delivery. The caller owns the private reviewed extraction.
func CaptureReviewedPackageDelivery(ctx context.Context, root, entry string, artifacts []string, selections []contract.PackageArchiveSelection) (contract.Bundle, error) {
	if !ValidReviewedPackageWorkflowEntry(entry) || !contract.SafeBundlePath(entry) {
		return contract.Bundle{}, fmt.Errorf("select a safe package workflow entry")
	}
	bundle := contract.Bundle{WorkflowFile: entry, Artifacts: slices.Clone(artifacts)}
	manifest, err := ReviewedPackageWorkflowManifest(root, entry)
	if err != nil {
		return contract.Bundle{}, err
	}

	total := 0
	if err := captureReviewedPackageFiles(ctx, root, "", &bundle, &total); err != nil {
		return contract.Bundle{}, err
	}
	if err := captureReviewedPackageDependencies(ctx, manifest, selections, &bundle, &total); err != nil {
		return contract.Bundle{}, err
	}
	if err := bundle.Validate(); err != nil {
		return contract.Bundle{}, err
	}
	return bundle, nil
}

// ReviewedPackageWorkflowManifest reads the package identity from an extracted
// immutable snapshot rather than the installed archive or its shared cache.
func ReviewedPackageWorkflowManifest(root, entry string) (*domain.PackageManifest, error) {
	bundle := contract.Bundle{WorkflowFile: entry}
	manifest := bundle.PackageWorkflowManifestPath()
	if manifest == "" {
		return nil, fmt.Errorf("select a safe package workflow entry")
	}
	return domain.ParsePackageManifest(filepath.Join(root, filepath.FromSlash(manifest)))
}

func captureReviewedPackageFiles(ctx context.Context, root, destination string, bundle *contract.Bundle, total *int) error {
	source, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer source.Close()

	return fs.WalkDir(source.FS(), ".", func(name string, file fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if file.IsDir() {
			return nil
		}

		if destination == "" && (name == "store" || strings.HasPrefix(name, "store/")) {
			return fmt.Errorf("the signed dependency store is reserved for selected archives")
		}
		deliveryPath := path.Join(destination, name)
		runtimeArtifact := bundle.IsPackageRuntimeArtifact(deliveryPath)
		if !contract.SafeBundlePath(deliveryPath) && !runtimeArtifact {
			return fmt.Errorf("package contains a path outside the signed workflow delivery contract")
		}
		if !file.Type().IsRegular() || len(bundle.Files) >= MaxWorkspaceDeliveryFiles {
			return fmt.Errorf("package exceeds the signed workflow delivery file bounds")
		}

		info, err := file.Info()
		if err != nil {
			return err
		}
		data, err := readBoundedReviewedWorkflowFile(source, filepath.Join(root, filepath.FromSlash(name)), MaxWorkspaceDeliveryBytes-*total)
		if err != nil {
			return fmt.Errorf("package file could not be captured within the signed workflow delivery bounds: %w", err)
		}
		*total += len(data)
		bundle.PackageRuntimeArtifacts = bundle.PackageRuntimeArtifacts || runtimeArtifact
		bundle.Files = append(bundle.Files, contract.BundleFile{Path: deliveryPath, Data: data, Executable: info.Mode().Perm()&0o111 != 0})
		return nil
	})
}
