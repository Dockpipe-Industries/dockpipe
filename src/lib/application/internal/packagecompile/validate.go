package packagecompile

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/application/internal/compileconfig"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/packagebuild"

	"gopkg.in/yaml.v3"
)

// validateCompileOutputs checks workflow and resolver tarballs under the compiled store for namespace
// and depends closure (compile order: resolvers → workflows). Local compiled workflows may omit
// namespace unless requireWorkflowNamespace is true (store/export path).
func validateCompileOutputsForMode(workdir string, requireWorkflowNamespace bool) error {
	return validateCompileOutputsScoped(workdir, requireWorkflowNamespace, nil, nil)
}

func validateCompileOutputsScoped(workdir string, requireWorkflowNamespace bool, workflowNames map[string]bool, resolverNames map[string]bool) error {
	repoRoot, err := filepath.Abs(workdir)
	if err != nil {
		return err
	}
	cfg, err := compileconfig.Load(repoRoot)
	if err != nil {
		return err
	}
	pkgs, err := infrastructure.PackagesRoot(workdir)
	if err != nil {
		return err
	}
	if known, packages, ok := inspectCompiledStore(pkgs, cfg, requireWorkflowNamespace, workflowNames, resolverNames); ok {
		mergeOtherCompiledPackageNames(known, repoRoot, cfg)
		for _, pkg := range packages {
			if err := validateArchiveDependencies(pkg.name, pkg.depends, known); err != nil {
				return err
			}
		}
		return nil
	}
	return validateCompileOutputsSeparately(repoRoot, pkgs, cfg, requireWorkflowNamespace, workflowNames, resolverNames)
}

// Keep the existing discovery and validation order for unusual inputs and for
// errors that may be preceded by a missing dependency in another archive.
func validateCompileOutputsSeparately(repoRoot, pkgs string, cfg *domain.DockpipeProjectConfig, requireWorkflowNamespace bool, workflowNames, resolverNames map[string]bool) error {
	known := compiledPackageNamesFromTarballs(pkgs)
	mergeOtherCompiledPackageNames(known, repoRoot, cfg)
	for _, kind := range []string{"workflows", "resolvers"} {
		matches, err := compiledStoreArchives(pkgs, kind)
		if err != nil {
			return err
		}
		selected := matches[:0]
		for _, archivePath := range matches {
			if shouldValidateCompiledTarball(kind, archivePath, workflowNames, resolverNames) {
				selected = append(selected, archivePath)
			}
		}
		err = scanCompiledArchives(selected, func(_ int, archivePath string) error {
			archive, err := packagebuild.IndexArchiveMembers(archivePath, retainCompileMetadata)
			if err != nil {
				return fmt.Errorf("validate %s: %w", archivePath, err)
			}
			pm, err := validateCompiledArchive(kind, archivePath, archive, cfg, requireWorkflowNamespace)
			if err != nil {
				return err
			}
			return validateArchiveDependencies(pm.Name, pm.Depends, known)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func mergeOtherCompiledPackageNames(known map[string]bool, repoRoot string, cfg *domain.DockpipeProjectConfig) {
	mergeCompiledPackageNamesFromCompileRoots(known, repoRoot, cfg)
	mergeCompiledPackageNamesFromConfiguredSources(known, repoRoot, cfg)
	mergeCompiledPackageNamesFromInstalledSources(known)
}

func compiledStoreArchives(root, kind string) ([]string, error) {
	singular := strings.TrimSuffix(kind, "s")
	pattern := filepath.Join(root, kind, "dockpipe-"+singular+"-*.tar.*")
	matches, err := filepath.Glob(pattern)
	selected := matches[:0]
	for _, archivePath := range matches {
		if packagebuild.IsPackageArchivePath(archivePath, singular) {
			selected = append(selected, archivePath)
		}
	}
	return selected, err
}

func validateCompiledArchive(kind, tgz string, archive *packagebuild.ArchiveMemberIndex, cfg *domain.DockpipeProjectConfig, requireWorkflowNamespace bool) (*domain.PackageManifest, error) {
	pmPathInTar, pm, err := readPackageManifestFromArchive(kind, archive)
	if err != nil {
		return nil, fmt.Errorf("validate %s: %w", tgz, err)
	}
	var ns string
	switch kind {
	case "workflows":
		wfName, err := packagebuild.WorkflowNameFromTarballMembers(archive.Paths)
		if err != nil {
			return nil, fmt.Errorf("validate %s: %w", tgz, err)
		}
		cfgPath := filepath.ToSlash(filepath.Join("workflows", wfName, "config.yml"))
		b, err := archive.ReadFile(cfgPath)
		if err != nil {
			return nil, fmt.Errorf("validate %s: %w", tgz, err)
		}
		if err := validateCompiledWorkflowConfig(cfgPath, archive.ReadFile); err != nil {
			return nil, fmt.Errorf("validate %s: %w", tgz, err)
		}
		ns = effectiveWorkflowNamespace(pm, b, cfg)
	case "resolvers":
		for _, m := range archive.Paths {
			if !compiledPackageWorkflowConfigEntry(m) {
				continue
			}
			if err := validateCompiledWorkflowConfig(m, archive.ReadFile); err != nil {
				return nil, fmt.Errorf("validate %s: %w", tgz, err)
			}
		}
		ns, err = effectiveResolverNamespaceFromArchive(pm, archive, cfg)
		if err != nil {
			return nil, fmt.Errorf("validate %s: %w", tgz, err)
		}
	}
	ns = strings.TrimSpace(ns)
	if ns == "" {
		if kind == "workflows" && !requireWorkflowNamespace {
			// Local compiled workflow tarballs are allowed to omit namespace.
			// Namespace remains relevant for store-facing resolution and packaged workflow selection.
		} else {
			return nil, fmt.Errorf("compiled %s package in %s must set namespace — see %s and docs/packages/package-model.md", kind, filepath.Base(tgz), pmPathInTar)
		}
	} else if err := domain.ValidateNamespace(ns); err != nil {
		return nil, fmt.Errorf("%s: %w", tgz, err)
	}
	return pm, nil
}

func validateArchiveDependencies(name string, dependencies []string, known map[string]bool) error {
	for _, dep := range dependencies {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		if !known[dep] {
			return fmt.Errorf("package %q requires missing package %q. Reinstall the parent package from its package catalog to install its dependencies; source-checkout authors can run dockpipe build", name, dep)
		}
	}
	return nil
}

func mergeCompiledPackageNamesFromCompileRoots(out map[string]bool, repoRoot string, cfg *domain.DockpipeProjectConfig) {
	for _, root := range compileconfig.WorkflowRoots(cfg, repoRoot) {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if filepath.Clean(path) == filepath.Clean(root) {
					return nil
				}
				return nil
			}
			if d.IsDir() || filepath.Base(path) != infrastructure.PackageManifestFilename {
				return nil
			}
			pm, err := domain.ParsePackageManifest(path)
			if err != nil {
				return nil
			}
			if name := strings.TrimSpace(pm.Name); name != "" {
				out[name] = true
			}
			return nil
		})
	}
}

func mergeCompiledPackageNamesFromConfiguredSources(out map[string]bool, repoRoot string, cfg *domain.DockpipeProjectConfig) {
	if cfg == nil || cfg.Packages.Sources == nil {
		return
	}
	for _, src := range *cfg.Packages.Sources {
		path := strings.TrimSpace(src.Path)
		if path == "" {
			continue
		}
		kind := domain.NormalizePackageSourceKind(src.Kind)
		resolved := path
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(repoRoot, filepath.Clean(resolved))
		}
		switch kind {
		case domain.PackageSourceKindStore:
			for name := range compiledPackageNamesFromTarballs(resolved) {
				out[name] = true
			}
		case domain.PackageSourceKindTarballDir:
			for name := range compiledPackageNamesFromTarballDir(resolved) {
				out[name] = true
			}
		}
	}
}

func mergeCompiledPackageNamesFromInstalledSources(out map[string]bool) {
	if globalRoot, err := infrastructure.GlobalPackagesRoot(); err == nil {
		for name := range compiledPackageNamesFromTarballs(globalRoot) {
			out[name] = true
		}
	}
	for _, root := range infrastructure.SystemPackagesRoots() {
		for name := range compiledPackageNamesFromTarballs(root) {
			out[name] = true
		}
	}
}

func shouldValidateCompiledTarball(kind, tgz string, workflowNames, resolverNames map[string]bool) bool {
	switch kind {
	case "workflows":
		if len(workflowNames) == 0 {
			return true
		}
		for name := range workflowNames {
			if packagebuild.MatchesVersionedTarball(tgz, "workflow", name) {
				return true
			}
		}
		return false
	case "resolvers":
		if len(resolverNames) == 0 {
			return true
		}
		for name := range resolverNames {
			if packagebuild.MatchesVersionedTarball(tgz, "resolver", name) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func validateCompileOutputs(workdir string) error {
	return validateCompileOutputsForMode(workdir, false)
}

func retainArchiveManifest(entry string) bool {
	return strings.HasSuffix(entry, "/"+infrastructure.PackageManifestFilename)
}

func retainCompileMetadata(entry string) bool {
	return retainArchiveManifest(entry) || compiledPackageWorkflowConfigEntry(entry) ||
		strings.HasSuffix(entry, "/resolver.yaml")
}

func readPackageManifestFromArchive(kind string, archive *packagebuild.ArchiveMemberIndex) (pathInTar string, pm *domain.PackageManifest, err error) {
	var wantSuffix string
	switch kind {
	case "workflows":
		wf, err := packagebuild.WorkflowNameFromTarballMembers(archive.Paths)
		if err != nil {
			return "", nil, err
		}
		wantSuffix = filepath.ToSlash(filepath.Join("workflows", wf, infrastructure.PackageManifestFilename))
	case "resolvers":
		var resName string
		for _, m := range archive.Paths {
			parts := strings.Split(m, "/")
			if len(parts) >= 3 && parts[0] == "resolvers" && parts[2] == infrastructure.PackageManifestFilename {
				resName = parts[1]
				break
			}
		}
		if resName == "" {
			return "", nil, fmt.Errorf("no resolvers/<name>/package.yml in archive")
		}
		wantSuffix = filepath.ToSlash(filepath.Join("resolvers", resName, infrastructure.PackageManifestFilename))
	default:
		return "", nil, fmt.Errorf("unknown kind %q", kind)
	}
	b, err := archive.ReadFile(wantSuffix)
	if err != nil {
		return "", nil, err
	}
	var m domain.PackageManifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		return "", nil, err
	}
	if err := domain.ValidatePackageManifest(&m); err != nil {
		return "", nil, err
	}
	return wantSuffix, &m, nil
}

func defaultNamespaceFromProjectConfig(cfg *domain.DockpipeProjectConfig) string {
	if cfg == nil || cfg.Packages.Namespace == nil {
		return ""
	}
	return strings.TrimSpace(*cfg.Packages.Namespace)
}

func effectiveWorkflowNamespace(pm *domain.PackageManifest, configYML []byte, cfg *domain.DockpipeProjectConfig) string {
	if s := strings.TrimSpace(pm.Namespace); s != "" {
		return s
	}
	var top struct {
		Namespace string `yaml:"namespace"`
	}
	if err := yaml.Unmarshal(configYML, &top); err == nil {
		if s := strings.TrimSpace(top.Namespace); s != "" {
			return s
		}
	}
	return defaultNamespaceFromProjectConfig(cfg)
}

func effectiveResolverNamespaceFromArchive(pm *domain.PackageManifest, archive *packagebuild.ArchiveMemberIndex, cfg *domain.DockpipeProjectConfig) (string, error) {
	if s := strings.TrimSpace(pm.Namespace); s != "" {
		return s, nil
	}
	var resName string
	for _, m := range archive.Paths {
		parts := strings.Split(m, "/")
		if len(parts) >= 2 && parts[0] == "resolvers" {
			resName = parts[1]
			break
		}
	}
	if resName == "" {
		return defaultNamespaceFromProjectConfig(cfg), nil
	}
	b, err := archive.ReadFile(filepath.ToSlash(filepath.Join("resolvers", resName, "resolver.yaml")))
	if err != nil || len(b) == 0 {
		return defaultNamespaceFromProjectConfig(cfg), nil
	}
	var aux struct {
		Namespace string `yaml:"namespace"`
	}
	if err := yaml.Unmarshal(b, &aux); err != nil {
		return "", err
	}
	if err := domain.ValidateNamespace(aux.Namespace); err != nil {
		return "", err
	}
	if s := strings.TrimSpace(aux.Namespace); s != "" {
		return s, nil
	}
	return defaultNamespaceFromProjectConfig(cfg), nil
}

func compiledPackageNamesFromTarballs(pkgsRoot string) map[string]bool {
	out := make(map[string]bool)
	for _, kind := range []string{"workflows", "resolvers"} {
		selected, _ := compiledStoreArchives(pkgsRoot, kind)

		names := make([]string, len(selected))
		_ = scanCompiledArchives(selected, func(index int, archivePath string) error {
			names[index] = compiledPackageNameFromTarball(kind, archivePath)
			return nil
		})
		for _, name := range names {
			if name != "" {
				out[name] = true
			}
		}
	}
	return out
}

func compiledPackageNameFromTarball(kind, archivePath string) string {
	archive, err := packagebuild.IndexArchiveMembers(archivePath, retainArchiveManifest)
	if err != nil {
		return ""
	}
	return compiledPackageNameFromArchive(kind, archive)
}

func compiledPackageNameFromArchive(kind string, archive *packagebuild.ArchiveMemberIndex) string {
	var manifestPath string
	switch kind {
	case "workflows":
		name, err := packagebuild.WorkflowNameFromTarballMembers(archive.Paths)
		if err != nil {
			return ""
		}
		manifestPath = filepath.ToSlash(filepath.Join("workflows", name, infrastructure.PackageManifestFilename))
	case "resolvers":
		for _, member := range archive.Paths {
			parts := strings.Split(member, "/")
			if len(parts) >= 3 && parts[0] == "resolvers" && parts[2] == infrastructure.PackageManifestFilename {
				manifestPath = member
				break
			}
		}
	}
	if manifestPath == "" {
		return ""
	}

	data, err := archive.ReadFile(manifestPath)
	if err != nil {
		return ""
	}
	var manifest domain.PackageManifest
	if yaml.Unmarshal(data, &manifest) != nil {
		return ""
	}
	return strings.TrimSpace(manifest.Name)
}

func compiledPackageNamesFromTarballDir(dir string) map[string]bool {
	out := make(map[string]bool)
	for _, pattern := range []string{
		"dockpipe-workflow-*.tar.*",
		"dockpipe-resolver-*.tar.*",
	} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, tgz := range matches {
			base := filepath.Base(tgz)
			switch {
			case strings.HasPrefix(base, "dockpipe-workflow-"):
				archive, err := packagebuild.IndexArchiveMembers(tgz, retainArchiveManifest)
				if err != nil {
					continue
				}
				wf, err := packagebuild.WorkflowNameFromTarballMembers(archive.Paths)
				if err != nil {
					continue
				}
				suffix := filepath.ToSlash(filepath.Join("workflows", wf, infrastructure.PackageManifestFilename))
				b, err := archive.ReadFile(suffix)
				if err != nil {
					continue
				}
				var pm domain.PackageManifest
				if yaml.Unmarshal(b, &pm) == nil {
					if n := strings.TrimSpace(pm.Name); n != "" {
						out[n] = true
					}
				}
			case strings.HasPrefix(base, "dockpipe-resolver-"):
				archive, err := packagebuild.IndexArchiveMembers(tgz, retainArchiveManifest)
				if err != nil {
					continue
				}
				var suffix string
				for _, m := range archive.Paths {
					parts := strings.Split(m, "/")
					if len(parts) >= 3 && parts[0] == "resolvers" && parts[2] == infrastructure.PackageManifestFilename {
						suffix = m
						break
					}
				}
				if suffix == "" {
					continue
				}
				b, err := archive.ReadFile(suffix)
				if err != nil {
					continue
				}
				var pm domain.PackageManifest
				if yaml.Unmarshal(b, &pm) == nil {
					if n := strings.TrimSpace(pm.Name); n != "" {
						out[n] = true
					}
				}
			}
		}
	}
	return out
}
