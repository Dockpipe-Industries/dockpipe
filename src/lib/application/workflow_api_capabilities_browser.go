package application

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/browserrender"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type browserService struct {
	parent          context.Context
	state           string
	local           *remote.Client
	localCredential string
	mu              sync.Mutex
	sessions        map[string]*browserSession
}

type browserSession struct {
	summary    api.BrowserSession
	renderer   *browserrender.Session
	ctx        context.Context
	cancel     context.CancelFunc
	checkScope func() error
}

type browserRef = api.BrowserReference

func registerBrowser(ctx context.Context, registry workflowapi.Capabilities, state string, local *remote.Client, localCredential string) error {
	service := &browserService{parent: ctx, state: state, local: local, localCredential: localCredential, sessions: make(map[string]*browserSession)}
	if err := workflowapi.Register(registry, "dockpipe.browser.catalog", "List granted worker browser renderers and network identities.", service.catalog); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.browser.open", "Open an isolated browser on the granted worker network.", service.open); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.browser.sessions", "List active browser sessions and exact target identities for client reconnect.", service.list); err != nil {
		return err
	}
	const actionHelp = "Use navigation for the active tab address and back/forward availability. " +
		"Use navigation-history for the active isolated tab history and pass before or after as history_cursor to page. " +
		"Use navigation-go with address to start a page load without a screenshot. " +
		"Use navigation-back, navigation-forward or navigation-reload to move without a screenshot. " +
		"Use navigation-stop to stop pending page loads in the active tab. " +
		"Use viewport to read pixel dimensions and viewport-resize with width and height to set them. " +
		"Use find with find.text to locate literal visible text in the active tab. " +
		"Use capture-export and capture-read with read_screenshot to retrieve a PNG in bounded chunks. " +
		"Use print to export the active tab to PDF and print-read with read_pdf to fetch chunks. " +
		"Navigate, capture, list/open/select/close tabs, or inspect accessibility with snapshot-controls. " +
		"Optional snapshot_filter fields role, name_contains and limit apply before the snapshot response limit. " +
		"Element click, scroll, type, clear, select, check, and uncheck require the latest snapshot_id and element_ref."
	if err := workflowapi.Register(registry, "dockpipe.browser.action", actionHelp, service.action, "image"); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.browser.close", "Close the isolated browser session.", service.close)
}

func (service *browserService) open(ctx context.Context, target contract.FeatureTarget) (browserRef, error) {
	if err := target.Validate(); err != nil {
		return browserRef{}, err
	}
	id, err := infrastructure.NewWorkflowRunID()
	if err != nil {
		return browserRef{}, err
	}

	service.mu.Lock()
	_, collision := service.sessions[id]
	if collision || len(service.sessions) >= browserrender.MaxRendererSessions {
		service.mu.Unlock()
		return browserRef{}, errors.New("browser session capacity is unavailable")
	}
	service.sessions[id] = nil
	service.mu.Unlock()
	opened := false
	defer func() {
		if !opened {
			service.mu.Lock()
			delete(service.sessions, id)
			service.mu.Unlock()
		}
	}()

	client, renderer, err := service.resolveTarget(ctx, target)
	if err != nil {
		return browserRef{}, err
	}
	defer client.HTTP.CloseIdleConnections()

	sessionCtx, cancel := context.WithTimeout(service.parent, 10*time.Minute)
	stopOpen := context.AfterFunc(ctx, cancel)
	dial := func(ctx context.Context, address string) (net.Conn, error) {
		return client.DialNetworkTCP(ctx, target, address)
	}
	var session *browserrender.Session
	if client == service.local {
		session, err = browserrender.OpenAuthenticatedSession(sessionCtx, renderer, 0, 0, service.localCredential, dial)
	} else {
		session, err = browserrender.OpenSession(sessionCtx, renderer, 0, 0, dial)
	}
	if err == nil {
		// The renderer cannot answer until its browser has initialized.
		var view browserrender.View
		view, err = session.Run(ctx, browserrender.Command{Kind: "viewport"})
		if err == nil && !view.Ready {
			err = errors.New("the isolated browser could not start")
		}
	}
	stopOpen()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = sessionCtx.Err()
	}
	if err != nil {
		if session != nil {
			session.Close()
		}
		cancel()
		return browserRef{}, err
	}

	expiry, _ := sessionCtx.Deadline()
	entry := &browserSession{
		summary:  api.BrowserSession{BrowserReference: browserRef{ID: id}, Target: target, ExpiresAt: expiry.UTC()},
		renderer: session, ctx: sessionCtx, cancel: cancel, checkScope: client.CheckScopedSession,
	}
	service.mu.Lock()
	service.sessions[id] = entry
	service.mu.Unlock()
	opened = true
	session.OnClose(func() {
		service.closeSession(id, entry)
		client.HTTP.CloseIdleConnections()
	})
	return browserRef{ID: id}, nil
}

func (service *browserService) list(ctx context.Context, _ noCapabilityArguments) ([]api.BrowserSession, error) {
	service.mu.Lock()
	entries := make([]*browserSession, 0, len(service.sessions))
	for _, entry := range service.sessions {
		if entry != nil {
			entries = append(entries, entry)
		}
	}
	service.mu.Unlock()

	active := make([]api.BrowserSession, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if service.check(entry) == nil {
			active = append(active, entry.summary)
		}
	}
	slices.SortFunc(active, func(left, right api.BrowserSession) int { return strings.Compare(left.ID, right.ID) })
	return active, nil
}

func (service *browserService) catalog(ctx context.Context, request api.CatalogRequest) ([]contract.NetworkCatalog, error) {
	return workflowWorkerCatalog(ctx, request, service.local, service.state,
		func(client *remote.Client, ctx context.Context) ([]contract.NetworkCatalog, error) {
			return client.BrowserNetworkCatalog(ctx)
		})
}

func (service *browserService) resolveTarget(ctx context.Context, target contract.FeatureTarget) (*remote.Client, string, error) {
	var localErr error
	if service.local != nil {
		renderer, err := browserRendererForTarget(ctx, service.local, target)
		if err == nil && renderer != "" {
			return service.local, renderer, nil
		}
		localErr = err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	if service.state != "" {
		client, err := remotecmd.OpenScopedClient(service.state)
		if err != nil {
			return nil, "", errors.Join(localErr, err)
		}
		renderer, err := browserRendererForTarget(ctx, client, target)
		if err == nil && renderer != "" {
			return client, renderer, nil
		}
		client.HTTP.CloseIdleConnections()
		if err != nil {
			return nil, "", errors.Join(localErr, err)
		}
	}
	if localErr != nil {
		return nil, "", localErr
	}
	return nil, "", errors.New("browser renderer unavailable for the exact granted target")
}

func browserRendererForTarget(ctx context.Context, client *remote.Client, target contract.FeatureTarget) (string, error) {
	catalog, err := client.BrowserNetworkCatalog(ctx)
	if err != nil {
		return "", err
	}
	for _, entry := range catalog {
		if entry.Target == target && entry.Enabled {
			return entry.BrowserRenderer, nil
		}
	}
	return "", nil
}

type browserAction = api.BrowserRequest

func (service *browserService) action(ctx context.Context, input browserAction) (browserrender.View, error) {
	service.mu.Lock()
	entry := service.sessions[input.ID]
	service.mu.Unlock()
	if entry == nil {
		return browserrender.View{}, errors.New("unknown browser session")
	}
	if err := service.check(entry); err != nil {
		return browserrender.View{}, err
	}

	return entry.renderer.Run(ctx, input.Command)
}

func (service *browserService) close(_ context.Context, input browserRef) (browserRef, error) {
	if !service.closeSession(input.ID, nil) {
		return browserRef{}, errors.New("unknown browser session")
	}
	return input, nil
}

func (service *browserService) check(entry *browserSession) error {
	if err := entry.ctx.Err(); err != nil {
		service.closeSession(entry.summary.ID, entry)
		return err
	}
	if entry.checkScope != nil {
		if err := entry.checkScope(); err != nil {
			service.closeSession(entry.summary.ID, entry)
			return err
		}
	}
	return nil
}

func (service *browserService) closeSession(id string, expected *browserSession) bool {
	service.mu.Lock()
	entry := service.sessions[id]
	if entry == nil || expected != nil && entry != expected {
		service.mu.Unlock()
		return false
	}
	delete(service.sessions, id)
	service.mu.Unlock()
	entry.cancel()
	entry.renderer.Close()
	return true
}
