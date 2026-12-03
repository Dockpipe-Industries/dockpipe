package application

import (
	"context"
	"errors"
	"fmt"
	"net"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/browserrender"
	"dockpipe/src/lib/infrastructure/remote"
)

type mcpLocalBrowserConfig struct {
	Chromium    string `json:"chromium"`
	Destination string `json:"destination"`
}

func startMCPLocalBrowser(ctx context.Context, config mcpLocalBrowserConfig) (*remote.LocalBrowserNetwork, error) {
	if err := contract.ValidateNetworkAddress(config.Destination); err != nil {
		return nil, err
	}
	engine := browserrender.EngineConfig{
		ChromiumPath: config.Chromium, BubblewrapPath: "/usr/bin/bwrap", SocatPath: "/usr/bin/socat",
		Width: 960, Height: 600,
	}
	probe, err := browserrender.StartEngine(ctx, engine, func(context.Context) (net.Conn, error) {
		return nil, errors.New("browser startup check has no browsing grant")
	})
	if err != nil {
		return nil, fmt.Errorf("local browser isolation check: %w", err)
	}
	if err := probe.Close(); err != nil {
		return nil, fmt.Errorf("local browser isolation cleanup: %w", err)
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	go func() {
		_ = browserrender.ServeRenderer(ctx, listener, engine.Width, engine.Height,
			func(ctx context.Context, dial browserrender.ProxyDial, width, height int) (browserrender.Engine, error) {
				viewport := engine
				viewport.Width, viewport.Height = width, height
				return browserrender.StartEngine(ctx, viewport, dial)
			})
	}()
	return &remote.LocalBrowserNetwork{Renderer: listener.Addr().String(), Destination: config.Destination}, nil
}
