package application

import (
	"context"
	"errors"
	"net"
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

type mcpBrowserService struct {
	parent     context.Context
	state      string
	local      *remote.Client
	mu         sync.Mutex
	id         string
	active     *browserrender.Session
	cancel     context.CancelFunc
	checkScope func() error
}

type mcpBrowserRef = api.BrowserReference

func registerMCPBrowser(ctx context.Context, registry workflowapi.Capabilities, state string, local *remote.Client) error {
	service := &mcpBrowserService{parent: ctx, state: state, local: local}
	if err := workflowapi.Register(registry, "dockpipe.browser.catalog", "List granted worker browser renderers and network identities.", service.catalog); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.browser.open", "Open an isolated browser on the granted worker network.", service.open); err != nil {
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

func (service *mcpBrowserService) open(ctx context.Context, target contract.FeatureTarget) (mcpBrowserRef, error) {
	service.mu.Lock()
	defer service.mu.Unlock()

	if service.active != nil {
		return mcpBrowserRef{}, errors.New("one browser session is already active")
	}
	if err := target.Validate(); err != nil {
		return mcpBrowserRef{}, err
	}

	client, renderer, err := service.resolveTarget(ctx, target)
	if err != nil {
		return mcpBrowserRef{}, err
	}
	defer client.HTTP.CloseIdleConnections()
	id, err := infrastructure.NewWorkflowRunID()
	if err != nil {
		return mcpBrowserRef{}, err
	}

	sessionCtx, cancel := context.WithTimeout(service.parent, 10*time.Minute)
	stopOpen := context.AfterFunc(ctx, cancel)
	session, err := browserrender.OpenSession(sessionCtx, renderer, 0, 0,
		func(ctx context.Context, address string) (net.Conn, error) {
			return client.DialNetworkTCP(ctx, target, address)
		})
	stopOpen()
	if err != nil {
		cancel()
		return mcpBrowserRef{}, err
	}

	service.id, service.active, service.cancel, service.checkScope = id, session, cancel, client.CheckScopedSession
	session.OnClose(func() {
		_ = service.closeSession(id)
		client.HTTP.CloseIdleConnections()
	})
	return mcpBrowserRef{ID: id}, nil
}

func (service *mcpBrowserService) catalog(ctx context.Context, _ mcpNoArguments) ([]contract.NetworkCatalog, error) {
	catalogs := make([]contract.NetworkCatalog, 0)
	if service.local != nil {
		local, err := service.local.BrowserNetworkCatalog(ctx)
		if err != nil {
			return nil, err
		}
		catalogs = append(catalogs, local...)
	}
	if service.state != "" {
		client, err := remotecmd.OpenScopedClient(service.state)
		if err != nil {
			return nil, err
		}
		defer client.HTTP.CloseIdleConnections()
		paired, err := client.BrowserNetworkCatalog(ctx)
		if err != nil {
			return nil, err
		}
		catalogs = append(catalogs, paired...)
	}
	return catalogs, nil
}

func (service *mcpBrowserService) resolveTarget(ctx context.Context, target contract.FeatureTarget) (*remote.Client, string, error) {
	if service.local != nil {
		renderer, err := browserRendererForTarget(ctx, service.local, target)
		if err != nil {
			return nil, "", err
		}
		if renderer != "" {
			return service.local, renderer, nil
		}
	}
	if service.state != "" {
		client, err := remotecmd.OpenScopedClient(service.state)
		if err != nil {
			return nil, "", err
		}
		renderer, err := browserRendererForTarget(ctx, client, target)
		if err == nil && renderer != "" {
			return client, renderer, nil
		}
		client.HTTP.CloseIdleConnections()
		if err != nil {
			return nil, "", err
		}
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

type mcpBrowserAction = api.BrowserRequest

func (service *mcpBrowserService) action(ctx context.Context, input mcpBrowserAction) (browserrender.View, error) {
	service.mu.Lock()
	if service.active == nil || input.ID != service.id {
		service.mu.Unlock()
		return browserrender.View{}, errors.New("unknown browser session")
	}
	session, check := service.active, service.checkScope
	service.mu.Unlock()
	if check != nil {
		if err := check(); err != nil {
			_ = service.closeSession(input.ID)
			return browserrender.View{}, err
		}
	}

	view, err := session.Run(ctx, input.Command)
	if err != nil {
		_ = service.closeSession(input.ID)
	}
	return view, err
}

func (service *mcpBrowserService) close(_ context.Context, input mcpBrowserRef) (mcpBrowserRef, error) {
	return input, service.closeSession(input.ID)
}

func (service *mcpBrowserService) closeSession(id string) error {
	service.mu.Lock()
	defer service.mu.Unlock()

	if service.active == nil || id != service.id {
		return errors.New("unknown browser session")
	}
	service.cancel()
	service.active.Close()
	service.active = nil
	service.id = ""
	service.cancel = nil
	service.checkScope = nil
	return nil
}
