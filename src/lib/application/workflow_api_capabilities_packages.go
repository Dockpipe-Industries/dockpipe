package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const maxPackageInventoryPageBytes = 20 << 10

func registerPackageInventory(registry workflowapi.Capabilities, workspace string) error {
	return workflowapi.Register(registry, "dockpipe.package.list",
		"List installed package metadata and warnings for the serving host. Continue with the returned snapshot and next_offset.",
		func(_ context.Context, input api.PackageInventoryRequest) (api.PackageInventoryPage, error) {
			return packageInventory(workspace, input)
		})
}

func packageInventory(workspace string, input api.PackageInventoryRequest) (api.PackageInventoryPage, error) {
	if input.Offset < 0 || input.Limit < 0 || input.Limit > 32 || (input.Offset != 0 && input.Snapshot == "") {
		return api.PackageInventoryPage{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid package inventory page"}
	}
	inventory, err := infrastructure.ListInstalledPackages(workspace)
	if err != nil {
		return api.PackageInventoryPage{}, err
	}
	encoded, err := json.Marshal(inventory)
	if err != nil {
		return api.PackageInventoryPage{}, err
	}
	digest := sha256.Sum256(encoded)
	snapshot := hex.EncodeToString(digest[:])
	if input.Snapshot != "" && input.Snapshot != snapshot {
		return api.PackageInventoryPage{}, &api.APIError{Status: http.StatusConflict, Message: "package inventory changed; start at offset zero"}
	}

	packageCount := len(inventory.Packages)
	count := packageCount + len(inventory.Warnings)
	if input.Offset > count {
		return api.PackageInventoryPage{}, &api.APIError{Status: http.StatusRequestedRangeNotSatisfiable, Message: "offset exceeds the package inventory"}
	}
	limit := input.Limit
	if limit == 0 {
		limit = 16
	}
	end := min(input.Offset+limit, count)
	page := api.PackageInventoryPage{
		PackageInventory: infrastructure.PackageInventory{
			Packages:    inventory.Packages[min(input.Offset, packageCount):min(end, packageCount)],
			Warnings:    inventory.Warnings[max(0, input.Offset-packageCount):max(0, end-packageCount)],
			InstallRoot: inventory.InstallRoot,
		},
		Snapshot:   snapshot,
		NextOffset: end,
		Done:       end == count,
	}
	// A singleton cannot be paginated further. The transport still enforces
	// its response limit on the encoded page.
	if end-input.Offset == 1 {
		return page, nil
	}

	encoded, err = json.Marshal(page)
	if err != nil {
		return api.PackageInventoryPage{}, err
	}
	if len(encoded) > maxPackageInventoryPageBytes {
		return api.PackageInventoryPage{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "package inventory page exceeds the response limit; reduce limit"}
	}
	return page, nil
}

func registerPackageRemoval(registry workflowapi.Capabilities, service *workflowapi.Service) error {
	return workflowapi.Register(registry, "dockpipe.package.prepare_remove",
		"Prepare an optional user-store package archive for operator-approved removal. Read the revision before approving it.",
		func(_ context.Context, input api.PackageRemovalRequest) (api.Validation, error) {
			digest, err := infrastructure.ReviewUserPackageRemoval(input.Path)
			if err != nil {
				return api.Validation{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
			}
			arguments := []string{"package", "uninstall", "--path", input.Path, "--expected-sha256", digest}
			return service.PrepareCommand(api.CommandRequest{Arguments: arguments}), nil
		})
}
