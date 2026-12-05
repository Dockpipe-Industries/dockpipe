package workflowapi

import (
	"context"
	"net/http"
	"time"

	"dockpipe/src/lib/domain/browser"
	contract "dockpipe/src/lib/domain/remote"
)

type BrowserReference struct {
	ID string `json:"id"`
}

type BrowserSession struct {
	BrowserReference
	Target    contract.FeatureTarget `json:"target"`
	ExpiresAt time.Time              `json:"expires_at"`
}

type BrowserRequest struct {
	ID      string          `json:"id"`
	Command browser.Command `json:"command"`
}

func (client *Client) BrowserCatalog(ctx context.Context) ([]contract.NetworkCatalog, error) {
	return client.BrowserCatalogFrom(ctx, CatalogRequest{})
}

func (client *Client) BrowserCatalogFrom(ctx context.Context, request CatalogRequest) ([]contract.NetworkCatalog, error) {
	var catalog []contract.NetworkCatalog
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.browser.catalog", request, &catalog)
	return catalog, err
}

func (client *Client) OpenBrowser(ctx context.Context, target contract.FeatureTarget) (BrowserReference, error) {
	var reference BrowserReference
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.browser.open", target, &reference)
	return reference, err
}

func (client *Client) ListBrowserSessions(ctx context.Context) ([]BrowserSession, error) {
	var sessions []BrowserSession
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.browser.sessions", struct{}{}, &sessions)
	return sessions, err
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

func (client *Client) ListBrowserTabs(ctx context.Context, session BrowserReference) (browser.TabState, error) {
	return client.browserTabs(ctx, session, browser.Command{Kind: "tab-list"})
}

func (client *Client) OpenBrowserTab(ctx context.Context, session BrowserReference) (browser.TabState, error) {
	return client.browserTabs(ctx, session, browser.Command{Kind: "tab-open"})
}

func (client *Client) SelectBrowserTab(ctx context.Context, session BrowserReference, tabID uint64) (browser.TabState, error) {
	return client.browserTabs(ctx, session, browser.Command{Kind: "tab-select", TabID: tabID})
}

func (client *Client) CloseBrowserTab(ctx context.Context, session BrowserReference, tabID uint64) (browser.TabState, error) {
	return client.browserTabs(ctx, session, browser.Command{Kind: "tab-close", TabID: tabID})
}

func (client *Client) browserTabs(ctx context.Context, session BrowserReference, command browser.Command) (browser.TabState, error) {
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: command})
	if err != nil {
		return browser.TabState{}, err
	}
	if !view.Ready || view.TabState == nil {
		return browser.TabState{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.TabState, nil
}

func (client *Client) BrowserNavigation(ctx context.Context, session BrowserReference) (browser.NavigationState, error) {
	return client.browserNavigation(ctx, session, "navigation")
}

func (client *Client) BrowserHistory(ctx context.Context, session BrowserReference) (browser.NavigationHistory, error) {
	return client.BrowserHistoryPage(ctx, session, "")
}

func (client *Client) BrowserHistoryPage(ctx context.Context, session BrowserReference, cursor string) (browser.NavigationHistory, error) {
	request := BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "navigation-history", HistoryCursor: cursor}}
	view, err := client.BrowserAction(ctx, request)
	if err != nil {
		return browser.NavigationHistory{}, err
	}
	if !view.Ready || view.History == nil {
		return browser.NavigationHistory{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.History, nil
}

func (client *Client) BrowserBack(ctx context.Context, session BrowserReference) (browser.NavigationState, error) {
	return client.browserNavigation(ctx, session, "navigation-back")
}

func (client *Client) BrowserForward(ctx context.Context, session BrowserReference) (browser.NavigationState, error) {
	return client.browserNavigation(ctx, session, "navigation-forward")
}

func (client *Client) ReloadBrowser(ctx context.Context, session BrowserReference) (browser.NavigationState, error) {
	return client.browserNavigation(ctx, session, "navigation-reload")
}

func (client *Client) StopBrowserLoading(ctx context.Context, session BrowserReference) (browser.NavigationState, error) {
	return client.browserNavigation(ctx, session, "navigation-stop")
}

func (client *Client) NavigateBrowser(ctx context.Context, session BrowserReference, address string) (browser.NavigationStart, error) {
	command := browser.Command{Kind: "navigation-go", Address: address}
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: command})
	if err != nil {
		return browser.NavigationStart{}, err
	}
	if !view.Ready || view.NavigationStart == nil {
		return browser.NavigationStart{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.NavigationStart, nil
}

func (client *Client) browserNavigation(ctx context.Context, session BrowserReference, kind string) (browser.NavigationState, error) {
	request := BrowserRequest{ID: session.ID, Command: browser.Command{Kind: kind}}
	view, err := client.BrowserAction(ctx, request)
	if err != nil {
		return browser.NavigationState{}, err
	}
	if !view.Ready || view.Navigation == nil {
		return browser.NavigationState{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.Navigation, nil
}

func (client *Client) BrowserViewport(ctx context.Context, session BrowserReference) (browser.Viewport, error) {
	return client.browserViewport(ctx, session, browser.Command{Kind: "viewport"})
}

func (client *Client) ResizeBrowserViewport(ctx context.Context, session BrowserReference, width, height int) (browser.Viewport, error) {
	return client.browserViewport(ctx, session, browser.Command{Kind: "viewport-resize", Width: width, Height: height})
}

func (client *Client) browserViewport(ctx context.Context, session BrowserReference, command browser.Command) (browser.Viewport, error) {
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: command})
	if err != nil {
		return browser.Viewport{}, err
	}
	if !view.Ready || view.Viewport == nil {
		return browser.Viewport{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.Viewport, nil
}

func (client *Client) BrowserSnapshot(ctx context.Context, session BrowserReference, filter *browser.SnapshotFilter) (browser.SemanticSnapshot, error) {
	command := browser.Command{Kind: "snapshot-controls", SnapshotFilter: filter}
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: command})
	if err != nil {
		return browser.SemanticSnapshot{}, err
	}
	if !view.Ready || view.Snapshot == nil {
		return browser.SemanticSnapshot{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.Snapshot, nil
}

func (client *Client) FindBrowserText(ctx context.Context, session BrowserReference, options browser.FindOptions) (browser.FindResult, error) {
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "find", Find: &options}})
	if err != nil {
		return browser.FindResult{}, err
	}
	if !view.Ready || view.Find == nil {
		return browser.FindResult{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.Find, nil
}

func (client *Client) PrintBrowser(ctx context.Context, session BrowserReference, options browser.PrintOptions) (browser.PDFExport, error) {
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "print", Print: &options}})
	if err != nil {
		return browser.PDFExport{}, err
	}
	if !view.Ready || view.PDF == nil {
		return browser.PDFExport{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.PDF, nil
}

func (client *Client) ReadBrowserPDF(ctx context.Context, session BrowserReference, input browser.PDFRead) (browser.PDFChunk, error) {
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "print-read", ReadPDF: &input}})
	if err != nil {
		return browser.PDFChunk{}, err
	}
	if !view.Ready || view.PDFChunk == nil {
		return browser.PDFChunk{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}
	return *view.PDFChunk, nil
}
