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
)

type mcpBrowserService struct {
	parent     context.Context
	state      string
	mu         sync.Mutex
	id         string
	active     *browserrender.Session
	cancel     context.CancelFunc
	checkScope func() error
}

type mcpBrowserRef struct {
	ID string `json:"id"`
}

func registerMCPBrowser(ctx context.Context, registry workflowapi.Capabilities, state string) error {
	service := &mcpBrowserService{parent: ctx, state: state}
	if err := registerMCPRemoteCatalog(registry, state, "dockpipe.browser.catalog", "List granted worker browser renderers and network identities.", (*remote.Client).BrowserNetworkCatalog); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.browser.open", "Open an isolated browser on the granted worker network.", service.open); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.browser.action", "Navigate, capture screenshots, or snapshot roles and names. For element-click and element-type use the latest snapshot_id and element_ref in the isolated session.", service.action, "image"); err != nil {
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

	client, err := remotecmd.OpenScopedClient(service.state)
	if err != nil {
		return mcpBrowserRef{}, err
	}
	defer client.HTTP.CloseIdleConnections()
	catalog, err := client.BrowserNetworkCatalog(ctx)
	if err != nil {
		return mcpBrowserRef{}, err
	}

	var renderer string
	for _, entry := range catalog {
		if entry.Target == target && entry.Enabled {
			renderer = entry.BrowserRenderer
			break
		}
	}
	if renderer == "" {
		return mcpBrowserRef{}, errors.New("browser renderer unavailable for the exact granted target")
	}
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

type mcpBrowserAction struct {
	ID      string                `json:"id"`
	Command browserrender.Command `json:"command"`
}

func (service *mcpBrowserService) action(ctx context.Context, input mcpBrowserAction) (browserrender.View, error) {
	service.mu.Lock()
	if service.active == nil || input.ID != service.id {
		service.mu.Unlock()
		return browserrender.View{}, errors.New("unknown browser session")
	}
	session, check := service.active, service.checkScope
	service.mu.Unlock()
	if err := check(); err != nil {
		_ = service.closeSession(input.ID)
		return browserrender.View{}, err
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
