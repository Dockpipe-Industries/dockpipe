package infrastructure

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	contract "dockpipe/src/lib/domain/remote"
)

// CaptureReviewedPackageDelivery retains an extracted package as a signed
// workflow delivery. The caller owns the private reviewed extraction.
func CaptureReviewedPackageDelivery(ctx context.Context, root, entry string, artifacts []string) (contract.Bundle, error) {
	bundle := contract.Bundle{WorkflowFile: entry, Artifacts: slices.Clone(artifacts)}
	source, err := os.OpenRoot(root)
	if err != nil {
		return contract.Bundle{}, err
	}
	defer source.Close()

	total := 0
	err = fs.WalkDir(source.FS(), ".", func(name string, file fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if file.IsDir() {
			return nil
		}
		runtimeArtifact := contract.IsPackageRuntimeArtifact(entry, name)
		if !contract.SafeBundlePath(name) && !runtimeArtifact {
			return fmt.Errorf("package contains a path outside the signed workflow delivery contract")
		}
		if !file.Type().IsRegular() || len(bundle.Files) >= MaxWorkspaceDeliveryFiles {
			return fmt.Errorf("package exceeds the signed workflow delivery file bounds")
		}

		info, err := file.Info()
		if err != nil {
			return err
		}
		data, err := readBoundedReviewedWorkflowFile(source, filepath.Join(root, filepath.FromSlash(name)), MaxWorkspaceDeliveryBytes-total)
		if err != nil {
			return fmt.Errorf("package file could not be captured within the signed workflow delivery bounds: %w", err)
		}
		total += len(data)
		bundle.PackageRuntimeArtifacts = bundle.PackageRuntimeArtifacts || runtimeArtifact
		bundle.Files = append(bundle.Files, contract.BundleFile{Path: name, Data: data, Executable: info.Mode().Perm()&0o111 != 0})
		return nil
	})
	if err != nil {
		return contract.Bundle{}, err
	}
	if err := bundle.Validate(); err != nil {
		return contract.Bundle{}, err
	}
	return bundle, nil
}
