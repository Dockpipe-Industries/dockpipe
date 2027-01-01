package packagecompile

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dockpipe/src/lib/application/internal/compileconfig"
	"dockpipe/src/lib/application/internal/packageversion"
	"dockpipe/src/lib/application/internal/treecopy"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/packagebuild"
	pipelangmaterialize "github.com/Dockpipe-Industries/pipelang/sdk/materialize"

	"gopkg.in/yaml.v3"
)

func cmdPackageCompileWorkflow(args []string) error {
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Print(packageCompileWorkflowUsageText)
		return nil
	}
	var err error
	args, err = injectCompileWorkdirFromProjectConfig(args)
	if err != nil {
		return err
	}
	var (
		workdir string
		src     string
		name    string
		force   bool
	)
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--workdir" && i+1 < len(args):
			workdir = args[i+1]
			i++
		case (args[i] == "--from" || args[i] == "--source") && i+1 < len(args):
			src = args[i+1]
			i++
		case args[i] == "--name" && i+1 < len(args):
			name = args[i+1]
			i++
		case args[i] == "--force":
			force = true
		case strings.HasPrefix(args[i], "-"):
			return fmt.Errorf("unknown option %s (try: dockpipe package compile workflow --help)", args[i])
		default:
			if src == "" {
				src = args[i]
				continue
			}
			return fmt.Errorf("unexpected argument %q", args[i])
		}
	}
	if workdir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		workdir = wd
	}
	if strings.TrimSpace(src) == "" {
		return fmt.Errorf("missing source directory (use --from <path> or a positional path)")
	}
	srcAbs, err := filepath.Abs(filepath.Clean(src))
	if err != nil {
		return err
	}
	return compileWorkflowOne(workdir, srcAbs, name, force)
}

// compileWorkflowOne validates YAML, materializes a streamable dockpipe-workflow-<name>-<ver>.tar.gz
// under packages/workflows/ (no expanded directory trees in the store).
func compileWorkflowOne(workdir, srcAbs, name string, force bool) error {
	_, err := compileWorkflowEntry(workdir, srcAbs, name, force)
	return err
}

// compileWorkflowEntry returns the exact compiled archive entry, including cache hits.
// Callers must not resolve a workflow name again after compilation selected its source.
func compileWorkflowEntry(workdir, srcAbs, name string, force bool) (string, error) {
	cfgPath := filepath.Join(srcAbs, "config.yml")
	if _, err := os.Stat(cfgPath); err != nil {
		return "", fmt.Errorf("workflow source must contain config.yml: %w", err)
	}
	if err := infrastructure.ValidateWorkflowYAML(cfgPath); err != nil {
		return "", fmt.Errorf("validate workflow: %w", err)
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return "", err
	}
	authoredConfig := b
	wf, err := domain.ParseWorkflowYAML(b)
	if err != nil {
		return "", fmt.Errorf("parse workflow: %w", err)
	}
	pkgName := strings.TrimSpace(name)
	if pkgName == "" {
		pkgName = strings.TrimSpace(wf.Name)
	}
	if pkgName == "" {
		pkgName = filepath.Base(srcAbs)
	}
	resolvedVersion, err := packageversion.ForSource(workdir, srcAbs, authoredPackageVersion(workdir))
	if err != nil {
		return "", err
	}
	opIDs := packageCompileIDs(workdir, map[string]string{
		"package": pkgName,
		"source":  filepath.ToSlash(srcAbs),
	})
	pw, err := infrastructure.PackagesWorkflowsDir(workdir)
	if err != nil {
		return "", err
	}
	var archive string
	err = infrastructure.RunOperationWithOptions(os.Stderr, "package.compile.workflow", "Compiling workflow package…", opIDs, infrastructure.OperationOptions{Spinner: false, ProgressEvery: packageCompileProgressEvery}, func() error {
		if err := os.MkdirAll(pw, 0o755); err != nil {
			return err
		}
		tarGlob := filepath.Join(pw, fmt.Sprintf("dockpipe-workflow-%s-*.tar.gz", packagebuild.SafeTarballToken(pkgName)))
		matches, err := compiledTarballsForPackage(tarGlob, "workflow", pkgName)
		if err != nil {
			return err
		}
		legacyDir := filepath.Join(pw, pkgName)
		rebuild := force
		if !force {
			latestTar := infrastructure.PickLatestModTimePath(matches)
			materialized, err := packagebuild.IsTarballExtractionSource(latestTar, infrastructure.TarballExtractCacheRoot(workdir), srcAbs)
			if err != nil {
				return err
			}
			if len(matches) > 0 {
				if latestTar == "" {
					rebuild = true
				} else {
					expectedName := fmt.Sprintf("dockpipe-workflow-%s-%s.tar.gz", packagebuild.SafeTarballToken(pkgName), packagebuild.SafeTarballToken(resolvedVersion))
					if filepath.Base(latestTar) != expectedName {
						if materialized {
							return fmt.Errorf("installed workflow archive version does not match its materialized source")
						}
						opIDs["rebuild_reason"] = "package_version_changed"
						rebuild = true
					}
					if ok, reason := compiledPackageWorkflowConfigsValid(latestTar); !ok {
						if materialized {
							return fmt.Errorf("installed workflow archive validation failed: %s", reason)
						}
						opIDs["rebuild_reason"] = "invalid_store_tarball"
						opIDs["validation_error"] = reason
						rebuild = true
					}
					if !rebuild {
						if materialized {
							opIDs["result"] = "skip"
							opIDs["skip_reason"] = "installed_tarball_materialization"
							opIDs["output"] = filepath.ToSlash(latestTar)
							archive = latestTar
							return nil
						}
						bound, err := workflowSourceBindingMatches(latestTar, srcAbs, authoredConfig)
						if err != nil {
							return err
						}
						if !bound {
							opIDs["rebuild_reason"] = "workflow_source_binding_changed"
						} else {
							stale, err := infrastructure.SourceDirNewerThanPath(srcAbs, latestTar)
							if err != nil {
								return err
							}
							if !stale {
								opIDs["result"] = "skip"
								opIDs["skip_reason"] = "up_to_date_tarball"
								opIDs["output"] = filepath.ToSlash(latestTar)
								archive = latestTar
								return nil
							}
							opIDs["rebuild_reason"] = "source_newer_than_tarball"
						}
						rebuild = true
					}
				}
			} else if _, err := os.Stat(legacyDir); err == nil {
				opIDs["rebuild_reason"] = "legacy_store_migration"
				rebuild = true
			}
		}
		staging, err := mkdirCompileStagingDir(workdir, "dockpipe-compile-wf-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		if err := treecopy.Copy(srcAbs, staging); err != nil {
			return fmt.Errorf("copy workflow: %w", err)
		}
		if err := runWorkflowCompileHooks(workdir, srcAbs, staging, wf.CompileHooks); err != nil {
			return err
		}
		b, err = os.ReadFile(filepath.Join(staging, "config.yml"))
		if err != nil {
			return err
		}
		wf, err = domain.ParseWorkflowYAML(b)
		if err != nil {
			return fmt.Errorf("parse workflow: %w", err)
		}
		if err := infrastructure.ValidateWorkflowYAML(filepath.Join(staging, "config.yml")); err != nil {
			return fmt.Errorf("validate workflow after compile_hooks: %w", err)
		}
		if err := ensureWorkflowImageEntrypoint(workdir, staging); err != nil {
			return fmt.Errorf("stage workflow image entrypoint: %w", err)
		}
		if _, err := pipelangmaterialize.MaterializeRoots([]string{staging}, true, ""); err != nil {
			return fmt.Errorf("compile pipelang artifacts: %w", err)
		}
		defaultVersion := resolvedVersion
		manifestPath := filepath.Join(staging, infrastructure.PackageManifestFilename)
		if _, err := os.Stat(manifestPath); os.IsNotExist(err) {
			pm := map[string]any{
				"schema":       1,
				"name":         pkgName,
				"version":      defaultVersion,
				"title":        "",
				"description":  "",
				"kind":         "workflow",
				"allow_clone":  true,
				"distribution": "source",
			}
			repoRoot, err := filepath.Abs(workdir)
			if err != nil {
				return err
			}
			if ns := strings.TrimSpace(wf.Namespace); ns != "" {
				pm["namespace"] = ns
			} else if pc, err := compileconfig.Load(repoRoot); err == nil && pc != nil && pc.Packages.Namespace != nil {
				if def := strings.TrimSpace(*pc.Packages.Namespace); def != "" {
					pm["namespace"] = def
				}
			}
			out, err := yaml.Marshal(pm)
			if err != nil {
				return err
			}
			if err := os.WriteFile(manifestPath, out, 0o644); err != nil {
				return err
			}
		}
		if err := mergeCompiledCatalogMetadata(manifestPath, filepath.Join(staging, "config.yml")); err != nil {
			return err
		}
		if err := infrastructure.ExportWorkflowControlArtifact(workdir, wf, staging); err != nil {
			return fmt.Errorf("stage prebuilt workflow control: %w", err)
		}
		pmParsed, err := readVersionedCompiledManifest(manifestPath, defaultVersion)
		if err != nil {
			return fmt.Errorf("package manifest: %w", err)
		}
		if spec := pmParsed.Standalone; spec != nil {
			if pmParsed.Name != pkgName {
				return fmt.Errorf("standalone package name must match workflow %q", pkgName)
			}
			payload, err := os.OpenInRoot(staging, filepath.FromSlash(spec.Executable))
			if err != nil {
				return fmt.Errorf("standalone executable: %w", err)
			}
			defer payload.Close()
			if err := packagebuild.VerifyStandalone(payload, spec.SHA256); err != nil {
				return err
			}
		}
		if err := writeCompiledWorkflowRuntimeArtifacts(workdir, staging, pkgName, wf, pmParsed); err != nil {
			return fmt.Errorf("write runtime artifacts: %w", err)
		}
		ver := strings.TrimSpace(pmParsed.Version)
		if ver == "" {
			ver = defaultVersion
		}
		outPath := filepath.Join(pw, fmt.Sprintf("dockpipe-workflow-%s-%s.tar.gz", packagebuild.SafeTarballToken(pkgName), packagebuild.SafeTarballToken(ver)))
		archiveDigest, err := packagebuild.WriteDirTarGzWithPrefix(staging, outPath, "workflows/"+pkgName)
		if err != nil {
			return err
		}
		if err := writeWorkflowSourceBinding(outPath, srcAbs, authoredConfig, archiveDigest); err != nil {
			return fmt.Errorf("write workflow source binding: %w", err)
		}
		// Keep the installed workflow usable until its replacement passes verification and is written.
		if rebuild {
			if n, err := infrastructure.InvalidateTarballExtractCacheExceptSource(workdir, "workflow", pkgName, srcAbs); err != nil {
				return err
			} else if n > 0 {
				opIDs["cache_invalidated"] = strconv.Itoa(n)
			}
			obsolete, err := obsoleteWorkflowArchives(matches, outPath)
			if err != nil {
				return err
			}
			if err := removeCompiledTarballs(obsolete); err != nil {
				return err
			}
			_ = os.RemoveAll(legacyDir)
		}
		opIDs["result"] = "compiled"
		opIDs["output"] = filepath.ToSlash(outPath)
		archive = outPath
		return nil
	})
	if err != nil {
		return "", err
	}
	if archive == "" {
		return "", fmt.Errorf("workflow compilation produced no selected archive")
	}
	return infrastructure.FormatTarWorkflowURI(archive, "workflows/"+pkgName+"/config.yml"), nil
}

// obsoleteWorkflowArchives excludes every path resolving to the new archive,
// including case variants on case-insensitive filesystems. Fail before cleanup
// if the archive identities cannot be established.
func obsoleteWorkflowArchives(matches []string, published string) ([]string, error) {
	current, err := os.Stat(published)
	if err != nil {
		return nil, err
	}
	var obsolete []string
	for _, path := range matches {
		candidate, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !os.SameFile(current, candidate) {
			obsolete = append(obsolete, path)
		}
	}
	return obsolete, nil
}

func runWorkflowCompileHooks(workdir, srcAbs, staging string, hooks []string) error {
	return runCompileHooksForStaging(workdir, srcAbs, staging, "workflow", hooks)
}
