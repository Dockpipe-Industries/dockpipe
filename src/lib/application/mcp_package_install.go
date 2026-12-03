package application

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/packagecatalog"
	"dockpipe/src/lib/infrastructure/packageplatform"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPPackageInstall(registry workflowapi.Capabilities, service *workflowapi.Service, sources map[string]string) error {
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
	if err := workflowapi.Register(registry, "dockpipe.package.sources", "List operator-configured source names for package install.",
		func(_ context.Context, _ mcpNoArguments) ([]string, error) {
			return names, nil
		}); err != nil {
		return err
	}

	client := packagecatalog.NewClient()
	return workflowapi.Register(registry, "dockpipe.package.prepare_install",
		"Prepare a package and its platform catalog for operator-approved installation from a configured source.",
		func(ctx context.Context, input api.PackageInstallRequest) (api.Validation, error) {
			manifest, found := sources[input.Source]
			if !found {
				return api.Validation{}, deniedMCPAction()
			}
			if input.Kind != "workflow" && input.Kind != "resolver" && input.Kind != "core" {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid package kind"}
			}
			if input.Name == "" || len(input.Name) > 256 || len(input.Codec) > 128 {
				return api.Validation{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid package name or codec"}
			}
			platform, err := packageplatform.Current()
			if err != nil {
				return api.Validation{}, err
			}
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			catalog, err := client.Load(ctx, manifest, platform)
			if err != nil {
				return api.Validation{}, err
			}
			return prepareMCPPackageInstall(service, input, manifest, catalog)
		})
}

func prepareMCPPackageInstall(service *workflowapi.Service, input api.PackageInstallRequest, manifest string, catalog packagecatalog.Catalog) (api.Validation, error) {
	codec := input.Codec
	if codec == "" {
		codec = "gzip"
	}
	for _, entry := range catalog.Packages {
		if entry.Kind != input.Kind || entry.Name != input.Name {
			continue
		}
		selected, err := packagecatalog.SelectArchive(entry, codec)
		if err != nil {
			return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
		}
		arguments := []string{"package", "install", "--remote", manifest, "--kind", entry.Kind, "--name", entry.Name,
			"--codec", codec, "--sha256", selected.SHA256, "--expected-catalog-sha256", catalog.Fingerprint()}
		return service.PrepareCommand(api.CommandRequest{Arguments: arguments}), nil
	}
	return api.Validation{}, &api.APIError{Status: http.StatusNotFound, Message: "package is absent from the configured catalog"}
}
