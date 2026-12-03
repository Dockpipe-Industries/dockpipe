package infrastructure

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/packagebuild"
)

const maxDependencyArchiveBytes = 4 << 20

type reviewedPackageDependency struct {
	root     string
	manifest *domain.PackageManifest
	digest   string
}

func captureReviewedPackageDependencies(ctx context.Context, main *domain.PackageManifest, selections []contract.PackageArchiveSelection, bundle *contract.Bundle, total *int) error {
	if len(selections) > contract.MaxBundlePackageDependencies {
		return fmt.Errorf("too many package dependency selections")
	}
	if len(selections) == 0 && len(main.Depends) == 0 && len(main.RequiresResolvers) == 0 {
		return nil
	}

	temporary, err := os.MkdirTemp("", "dockpipe-reviewed-dependencies-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)

	selected := make(map[string]reviewedPackageDependency, len(selections))
	manifests := make(map[string]*domain.PackageManifest, len(selections))
	for index, selection := range selections {
		dependency, err := snapshotPackageDependency(ctx, filepath.Join(temporary, strconv.Itoa(index)), selection)
		if err != nil {
			return err
		}
		name := dependency.manifest.Name
		if name == main.Name || selected[name].manifest != nil {
			return fmt.Errorf("select exactly one archive per dependency package")
		}
		selected[name] = dependency
		manifests[name] = dependency.manifest
	}

	if err := contract.ValidatePackageDependencyClosure(main, manifests); err != nil {
		return err
	}

	names := make([]string, 0, len(selected))
	for name := range selected {
		names = append(names, name)
	}
	slices.Sort(names)
	bundle.PackageDependencyDigests = make(map[string]string, len(selected))
	for _, name := range names {
		dependency := selected[name]
		bundle.PackageDependencyDigests[name] = dependency.digest
		destination := path.Join("store", dependency.manifest.Kind+"s", name)
		if err := captureReviewedPackageFiles(ctx, dependency.root, destination, bundle, total); err != nil {
			return err
		}
	}
	return nil
}

func snapshotPackageDependency(ctx context.Context, temporary string, selection contract.PackageArchiveSelection) (reviewedPackageDependency, error) {
	if err := os.Mkdir(temporary, 0o700); err != nil {
		return reviewedPackageDependency{}, err
	}
	archive := filepath.Join(temporary, filepath.Base(selection.Archive))
	digest, err := snapshotUserPackageArchive(ctx, selection.Archive, archive, "", maxDependencyArchiveBytes)
	if err != nil {
		return reviewedPackageDependency{}, fmt.Errorf("could not snapshot selected dependency archive: %w", err)
	}
	if selection.SHA256 != "" && digest != selection.SHA256 {
		return reviewedPackageDependency{}, ErrReviewedPackageChanged
	}

	extracted := filepath.Join(temporary, "package")
	if err := packagebuild.ExtractPackageArchiveBounded(ctx, archive, extracted, maxDependencyArchiveBytes); err != nil {
		return reviewedPackageDependency{}, err
	}
	categories, err := os.ReadDir(extracted)
	if err != nil || len(categories) != 1 || !categories[0].IsDir() {
		return reviewedPackageDependency{}, fmt.Errorf("dependency archive must contain a single package category")
	}
	category := categories[0].Name()
	if category != "workflows" && category != "resolvers" {
		return reviewedPackageDependency{}, fmt.Errorf("dependency archive must contain a workflow or resolver package")
	}
	packages, err := os.ReadDir(filepath.Join(extracted, category))
	if err != nil || len(packages) != 1 || !packages[0].IsDir() {
		return reviewedPackageDependency{}, fmt.Errorf("dependency archive must contain exactly one package")
	}
	root := filepath.Join(extracted, category, packages[0].Name())
	manifest, err := domain.ParsePackageManifest(filepath.Join(root, PackageManifestFilename))
	if err != nil {
		return reviewedPackageDependency{}, err
	}
	if manifest.Kind+"s" != category || !contract.SafeBundlePath(manifest.Name) || filepath.Base(manifest.Name) != manifest.Name {
		return reviewedPackageDependency{}, fmt.Errorf("invalid dependency package identity")
	}
	return reviewedPackageDependency{root: root, manifest: manifest, digest: digest}, nil
}
