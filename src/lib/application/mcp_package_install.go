package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/packagecatalog"
	"dockpipe/src/lib/infrastructure/packageplatform"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPPackageSources(registry workflowapi.Capabilities, service *workflowapi.Service, sources map[string]string, browse, install bool) error {
	if len(sources) > 32 {
		return errors.New("at most 32 package sources may be configured")
	}

	names := make([]string, 0, len(sources))
	for name, manifest := range sources {
		if !contract.ValidID(name) || len(manifest) > 2048 {
			return errors.New("package sources require a bounded identifier and manifest URL")
		}
		if err := packagecatalog.ValidateRemote(manifest); err != nil {
			return fmt.Errorf("package source %q: %w", name, err)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if err := workflowapi.Register(registry, "dockpipe.package.sources", "List operator-configured HTTPS package source names.",
		func(_ context.Context, _ mcpNoArguments) ([]string, error) {
			return names, nil
		}); err != nil {
		return err
	}

	sourceCatalog := mcpPackageSources{sources: sources, client: packagecatalog.NewClient()}
	if browse {
		if err := workflowapi.Register(registry, "dockpipe.package.catalog",
			"Browse the serving platform's packages from an operator-configured HTTPS catalog.", sourceCatalog.browse); err != nil {
			return err
		}
	}
	if !install {
		return nil
	}
	return workflowapi.Register(registry, "dockpipe.package.prepare_install",
		"Prepare an operator-approved installation from a configured source. Pass the version and archive digest to select the exact Marketplace entry.",
		func(ctx context.Context, input api.PackageInstallRequest) (api.Validation, error) {
			if input.Kind != "workflow" && input.Kind != "resolver" && input.Kind != "core" {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid package kind"}
			}
			if input.Name == "" || len(input.Name) > 256 || len(input.Version) > 256 || len(input.Codec) > 128 {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid package name, version or codec"}
			}
			if input.ArchiveSHA256 != "" {
				decoded, err := hex.DecodeString(input.ArchiveSHA256)
				if err != nil || len(decoded) != sha256.Size {
					return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "archive_sha256 must be a SHA-256 digest"}
				}
			}
			catalog, err := sourceCatalog.load(ctx, input.Source)
			if err != nil {
				return api.Validation{}, err
			}
			manifest := sources[input.Source]
			return prepareMCPPackageInstall(service, input, manifest, catalog)
		})
}

type mcpPackageSources struct {
	sources map[string]string
	client  *packagecatalog.Client
}

func (sources mcpPackageSources) load(ctx context.Context, name string) (packagecatalog.Catalog, error) {
	manifest, found := sources.sources[name]
	if !found {
		return packagecatalog.Catalog{}, deniedMCPAction()
	}
	platform, err := packageplatform.Current()
	if err != nil {
		return packagecatalog.Catalog{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return sources.client.Load(ctx, manifest, platform)
}

func prepareMCPPackageInstall(service *workflowapi.Service, input api.PackageInstallRequest, manifest string, catalog packagecatalog.Catalog) (api.Validation, error) {
	digest := catalog.Fingerprint()
	if input.CatalogSHA256 != "" && input.CatalogSHA256 != digest {
		return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "package catalog changed; refresh discovery before preparing an install"}
	}
	codec := input.Codec
	if codec == "" {
		codec = "gzip"
	}
	for _, entry := range catalog.Packages {
		if entry.Kind != input.Kind || entry.Name != input.Name {
			continue
		}
		if input.Version != "" && input.Version != entry.Version {
			return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "package version changed; refresh the selected catalog entry"}
		}
		selected, err := packagecatalog.SelectArchive(entry, codec)
		if err != nil {
			return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
		}
		if input.ArchiveSHA256 != "" && !strings.EqualFold(input.ArchiveSHA256, selected.SHA256) {
			return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "package archive changed; refresh the selected catalog entry"}
		}
		arguments := []string{"package", "install", "--remote", manifest, "--kind", entry.Kind, "--name", entry.Name,
			"--codec", codec, "--sha256", selected.SHA256, "--expected-catalog-sha256", digest}
		return service.PrepareCommand(api.CommandRequest{Arguments: arguments}), nil
	}
	return api.Validation{}, &api.APIError{Status: http.StatusNotFound, Message: "package is absent from the configured catalog"}
}
