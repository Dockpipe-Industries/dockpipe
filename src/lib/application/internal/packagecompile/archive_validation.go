package packagecompile

import (
	"errors"
	"sync/atomic"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure/packagebuild"
)

// Deferred dependency records share one budget the size of a single archive
// metadata cache. The separate passes keep supporting larger legacy stores.
const deferredDependencyBudget = 8 << 20
const archiveInspectionBytes = 96

var errDeferredDependencyBudget = errors.New("deferred dependency metadata exceeds budget")

type compiledArchiveDependencies struct {
	name    string
	depends []string
}

type compiledArchiveInspection struct {
	name         string
	dependencies compiledArchiveDependencies
}

func inspectCompiledStore(pkgs string, cfg *domain.DockpipeProjectConfig, requireWorkflowNamespace bool, workflowNames, resolverNames map[string]bool) (map[string]bool, []compiledArchiveDependencies, bool) {
	known := make(map[string]bool)
	var dependencies []compiledArchiveDependencies
	var remaining atomic.Int64
	remaining.Store(deferredDependencyBudget)

	for _, kind := range []string{"workflows", "resolvers"} {
		archives, err := compiledStoreArchives(pkgs, kind)
		if err != nil {
			return nil, nil, false
		}
		for _, archivePath := range archives {
			if !isRegularGzipArchive(archivePath) {
				return nil, nil, false
			}
		}

		// Charge the result records before allocating them. The remaining
		// budget covers package names and the retained dependency strings.
		if len(archives) > deferredDependencyBudget/archiveInspectionBytes ||
			remaining.Add(-int64(len(archives))*archiveInspectionBytes) < 0 {
			return nil, nil, false
		}
		inspections := make([]compiledArchiveInspection, len(archives))
		err = scanCompiledArchives(archives, func(index int, archivePath string) error {
			selected := shouldValidateCompiledTarball(kind, archivePath, workflowNames, resolverNames)
			result, err := inspectCompiledArchive(kind, archivePath, cfg, requireWorkflowNamespace, selected, &remaining)
			if err != nil {
				return err
			}
			inspections[index] = result
			return nil
		})
		if err != nil {
			return nil, nil, false
		}
		for _, inspection := range inspections {
			if inspection.name != "" {
				known[inspection.name] = true
			}
			if len(inspection.dependencies.depends) != 0 {
				dependencies = append(dependencies, inspection.dependencies)
			}
		}
	}
	return known, dependencies, true
}

func inspectCompiledArchive(kind, path string, cfg *domain.DockpipeProjectConfig, requireWorkflowNamespace, selected bool, remaining *atomic.Int64) (compiledArchiveInspection, error) {
	if !selected {
		result := compiledArchiveInspection{name: compiledPackageNameFromTarball(kind, path)}
		if remaining.Add(-int64(len(result.name))) < 0 {
			return compiledArchiveInspection{}, errDeferredDependencyBudget
		}
		return result, nil
	}

	archive, err := packagebuild.IndexArchiveMembers(path, retainCompileMetadata)
	if err != nil {
		return compiledArchiveInspection{}, err
	}
	manifest, err := validateCompiledArchive(kind, path, archive, cfg, requireWorkflowNamespace)
	if err != nil {
		return compiledArchiveInspection{}, err
	}

	result := compiledArchiveInspection{name: compiledPackageNameFromArchive(kind, archive)}
	size := int64(len(result.name))
	if len(manifest.Depends) > 0 {
		size += int64(len(manifest.Name))
		for _, dependency := range manifest.Depends {
			size += 32 + int64(len(dependency))
			if size > deferredDependencyBudget {
				return compiledArchiveInspection{}, errDeferredDependencyBudget
			}
		}
		result.dependencies = compiledArchiveDependencies{name: manifest.Name, depends: manifest.Depends}
	}
	if remaining.Add(-size) < 0 {
		return compiledArchiveInspection{}, errDeferredDependencyBudget
	}
	return result, nil
}
