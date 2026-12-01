//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
)

const maxRendererProxyStreams = 32

type chromiumEgress struct {
	listener   *net.UnixListener
	directory  string
	socketPath string
	closeOnce  sync.Once
}

func openRendererProxy(ctx context.Context, dial ProxyDial) (*chromiumEgress, error) {
	// Unix socket names are limited by sockaddr_un; use a short private directory.
	directory, err := os.MkdirTemp("/tmp", "dockpipe-renderer-")
	if err != nil {
		return nil, fmt.Errorf("create Chromium egress directory: %w", err)
	}

	socketPath := filepath.Join(directory, "egress.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		_ = os.Remove(directory)
		return nil, fmt.Errorf("open Chromium egress socket: %w", err)
	}
	if err := os.Chmod(socketPath, 0600); err != nil {
		_ = listener.Close()
		_ = os.Remove(directory)
		return nil, fmt.Errorf("protect Chromium egress socket: %w", err)
	}

	proxy := &chromiumEgress{listener: listener, directory: directory, socketPath: socketPath}
	go proxy.accept(ctx, dial)

	return proxy, nil
}

func (proxy *chromiumEgress) accept(ctx context.Context, dial ProxyDial) {
	slots := make(chan struct{}, maxRendererProxyStreams)
	for {
		connection, err := proxy.listener.AcceptUnix()
		if err != nil {
			return
		}

		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				proxyRendererConnection(ctx, dial, connection)
			}()
		default:
			_ = connection.Close()
		}
	}
}

func proxyRendererConnection(ctx context.Context, dial ProxyDial, client *net.UnixConn) {
	defer client.Close()

	upstream, err := dial(ctx)
	if err != nil || upstream == nil {
		return
	}
	defer upstream.Close()

	stop := context.AfterFunc(ctx, func() {
		_ = upstream.Close()
		_ = client.Close()
	})
	defer stop()

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		_, err := io.Copy(upstream, client)
		if half, ok := upstream.(interface{ CloseWrite() error }); ok && err == nil {
			_ = half.CloseWrite()
			return
		}

		_ = upstream.Close()
	}()

	_, _ = io.Copy(client, upstream)
	_ = client.Close()
	_ = upstream.Close()
	<-clientDone
}

func (proxy *chromiumEgress) close() {
	proxy.closeOnce.Do(func() {
		_ = proxy.listener.Close()
		_ = os.Remove(proxy.directory)
	})
}
