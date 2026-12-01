package network

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

// BrowserProxy belongs to one foreground browser view and one worker lifetime.
type BrowserProxy struct {
	Port     int
	Password string
	cancel   context.CancelFunc
	context  context.Context
}

func (session *Session) StartBrowserProxy(request context.Context, target contract.FeatureTarget, address string) (*BrowserProxy, error) {
	if _, err := mobileBrowserURL(address); err != nil {
		return nil, err
	}
	if session.expired() {
		return nil, ErrSessionExpired
	}

	lifetime, cancel := session.browserProxyLifetime()
	abortStart := context.AfterFunc(request, cancel)
	listener, server, password, err := remote.StartNetworkProxy(lifetime, session.client, target)
	detached := abortStart()
	if err != nil {
		cancel()
		return nil, viewError(err)
	}
	if !detached || request.Err() != nil {
		cancel()
		_ = listener.Close()
		return nil, context.Canceled
	}
	if err := lifetime.Err(); err != nil {
		cancel()
		_ = listener.Close()
		return nil, ErrSessionExpired
	}
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		cancel()
		_ = listener.Close()
		return nil, errors.New("browser proxy did not publish a loopback port")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 {
		cancel()
		_ = listener.Close()
		return nil, errors.New("browser proxy published an invalid loopback port")
	}

	stop := context.AfterFunc(lifetime, func() {
		_ = listener.Close()
		_ = server.Close()
	})
	go func() {
		_ = server.Serve(listener)
		cancel()
		stop()
		_ = server.Close()
	}()
	go session.watchBrowserProxy(lifetime, cancel, target)

	return &BrowserProxy{Port: port, Password: password, cancel: cancel, context: lifetime}, nil
}

func (session *Session) browserProxyLifetime() (context.Context, context.CancelFunc) {
	if !session.expiresAt.IsZero() {
		return context.WithDeadline(context.Background(), session.expiresAt)
	}
	return context.WithCancel(context.Background())
}

func (proxy *BrowserProxy) Close() {
	proxy.cancel()
}

func (proxy *BrowserProxy) Active() bool {
	return proxy.context.Err() == nil
}

func (session *Session) watchBrowserProxy(ctx context.Context, stop context.CancelFunc, target contract.FeatureTarget) {
	// The relay independently checks every stream. Catalog polling also
	// closes idle views when their selected lifetime is withdrawn.
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		query, cancel := context.WithTimeout(ctx, 2*time.Second)
		catalog, err := session.MobileBrowserCatalog(query)
		cancel()
		if err != nil || !hasBrowserProxyTarget(catalog, target) {
			stop()
			return
		}
	}
}

func hasBrowserProxyTarget(catalog []contract.NetworkCatalog, target contract.FeatureTarget) bool {
	for _, candidate := range catalog {
		if candidate.Target == target {
			return true
		}
	}
	return false
}
