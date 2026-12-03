package application

import (
	"context"
	"encoding/json"
	"net/http"

	"dockpipe/src/lib/domain/packagecontract"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func (sources mcpPackageSources) browse(ctx context.Context, input api.PackageCatalogRequest) (api.PackageCatalogPage, error) {
	if input.Offset < 0 || input.Limit < 0 || input.Limit > 32 || (input.Offset != 0 && input.Snapshot == "") {
		return api.PackageCatalogPage{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid package catalog page"}
	}
	catalog, err := sources.load(ctx, input.Source)
	if err != nil {
		return api.PackageCatalogPage{}, err
	}
	visible := catalog.Discovery(input.IncludeHidden)
	digest := catalog.Fingerprint()
	snapshot := digest + ":visible"
	if input.IncludeHidden {
		snapshot = digest + ":all"
	}
	if input.Snapshot != "" && input.Snapshot != snapshot {
		return api.PackageCatalogPage{}, &api.APIError{Status: http.StatusConflict, Message: "package catalog view changed; start at offset zero"}
	}
	if input.Offset > len(visible.Packages) {
		return api.PackageCatalogPage{}, &api.APIError{Status: http.StatusRequestedRangeNotSatisfiable, Message: "offset exceeds the package catalog"}
	}
	limit := input.Limit
	if limit == 0 {
		limit = 16
	}
	end := min(input.Offset+limit, len(visible.Packages))
	page := api.PackageCatalogPage{
		RemoteCatalog: packagecontract.RemoteCatalog{
			Manifest: visible.Manifest,
			Platform: visible.Platform,
			Packages: visible.Packages[input.Offset:end],
		},
		CatalogSHA256: digest,
		Snapshot:      snapshot,
		NextOffset:    end,
		Done:          end == len(visible.Packages),
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		return api.PackageCatalogPage{}, err
	}
	if len(encoded) > maxPackageInventoryPageBytes {
		return api.PackageCatalogPage{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "package catalog page exceeds the response limit; reduce limit"}
	}
	return page, nil
}
