package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/domain/browser"
	contract "dockpipe/src/lib/domain/remote"
)

type BrowserReference struct {
	ID string `json:"id"`
}

type BrowserRequest struct {
	ID      string          `json:"id"`
	Command browser.Command `json:"command"`
}

func (client *Client) BrowserCatalog(ctx context.Context) ([]contract.NetworkCatalog, error) {
	var catalog []contract.NetworkCatalog
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.browser.catalog", struct{}{}, &catalog)
	return catalog, err
}

func (client *Client) OpenBrowser(ctx context.Context, target contract.FeatureTarget) (BrowserReference, error) {
	var reference BrowserReference
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.browser.open", target, &reference)
	return reference, err
}

func (client *Client) BrowserAction(ctx context.Context, request BrowserRequest) (browser.View, error) {
	var view browser.View
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.browser.action", request, &view)
	return view, err
}

func (client *Client) CloseBrowser(ctx context.Context, input BrowserReference) (BrowserReference, error) {
	var reference BrowserReference
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.browser.close", input, &reference)
	return reference, err
}
