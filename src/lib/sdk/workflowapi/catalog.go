package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/domain/packagecontract"
)

// Catalog returns the configured workspace's workflow, resolver and runtime catalog.
func (client *Client) Catalog(ctx context.Context) (packagecontract.Catalog, error) {
	var catalog packagecontract.Catalog
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.catalog.list", struct{}{}, &catalog)
	return catalog, err
}
