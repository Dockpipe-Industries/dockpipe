package network

import (
	"context"
	"errors"
	"net"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/browserrender"
)

func (session *Session) OpenRenderedBrowser(request context.Context, selected contract.FeatureTarget, width, height int) (*browserrender.Session, error) {
	if selected.Validate() != nil {
		return nil, errors.New("choose a browser machine")
	}
	catalog, err := session.MobileBrowserCatalog(request)
	if err != nil {
		return nil, err
	}
	for _, machine := range catalog {
		if machine.Target == selected && machine.BrowserRenderer != "" {
			return session.connectRenderer(request, machine, width, height)
		}
	}
	return nil, errors.New("the selected machine no longer offers interactive browsing")
}

func (session *Session) connectRenderer(request context.Context, machine contract.NetworkCatalog, width, height int) (*browserrender.Session, error) {
	lifetime, cancel := session.browserProxyLifetime()
	stop := context.AfterFunc(request, cancel)
	rendered, err := browserrender.OpenSession(lifetime, machine.BrowserRenderer, width, height, func(ctx context.Context, address string) (net.Conn, error) {
		return session.client.DialNetworkTCP(ctx, machine.Target, address)
	})
	detached := stop()
	if err != nil {
		cancel()
		return nil, errors.New("the paired browser renderer did not connect")
	}
	if !detached || request.Err() != nil {
		cancel()
		rendered.Close()
		return nil, context.Canceled
	}

	rendered.OnClose(cancel)
	return rendered, nil
}
