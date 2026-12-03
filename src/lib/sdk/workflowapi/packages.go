package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/domain/packagecontract"
)

type PackageInventoryRequest struct {
	Offset   int    `json:"offset,omitempty" jsonschema:"Next offset previously returned by the inventory"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum records per page from 1 to 32; defaults to 16"`
	Snapshot string `json:"snapshot,omitempty" jsonschema:"Inventory digest returned on the first page; required after offset zero"`
}

type PackageInventoryPage struct {
	packagecontract.PackageInventory
	Snapshot   string `json:"snapshot"`
	NextOffset int    `json:"next_offset"`
	Done       bool   `json:"done"`
}

func (client *Client) ListInstalledPackages(ctx context.Context, input PackageInventoryRequest) (PackageInventoryPage, error) {
	var result PackageInventoryPage
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.package.list", input, &result)
	return result, err
}
