package browserrender

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"dockpipe/src/lib/infrastructure/remote"
)

type privateRendererProxy struct {
	context  context.Context
	cancel   context.CancelFunc
	incoming chan net.Conn
	slots    chan struct{}
	server   *http.Server
	finished chan struct{}
}

func newRendererProxy(parent context.Context, dial DialDestination) *privateRendererProxy {
	ctx, cancel := context.WithCancel(parent)
	proxy := &privateRendererProxy{
		context: ctx, cancel: cancel, incoming: make(chan net.Conn), slots: make(chan struct{}, 16),
		finished: make(chan struct{}),
		server: &http.Server{
			Handler:           remote.NewPrivateStreamProxy(ctx, dial),
			ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 32 << 10,
		},
	}
	go func() {
		defer close(proxy.finished)
		_ = proxy.server.Serve(proxyListener{proxy: proxy})
	}()
	return proxy
}

func (proxy *privateRendererProxy) Dial(ctx context.Context) (net.Conn, error) {
	select {
	case proxy.slots <- struct{}{}:
	default:
		return nil, errors.New("browser proxy connection capacity reached")
	}
	local, client := net.Pipe()
	conn := &proxyServerConn{Conn: local}
	conn.release = func() { <-proxy.slots }
	stop := context.AfterFunc(proxy.context, func() { _ = local.Close() })
	conn.stop = stop

	select {
	case <-ctx.Done():
		_ = conn.Close()
		_ = client.Close()
		return nil, ctx.Err()
	case <-proxy.context.Done():
		_ = conn.Close()
		_ = client.Close()
		return nil, net.ErrClosed
	case proxy.incoming <- conn:
		return client, nil
	}
}

func (proxy *privateRendererProxy) Close() {
	proxy.cancel()
	_ = proxy.server.Close()
	<-proxy.finished
}

type proxyListener struct {
	proxy *privateRendererProxy
}

func (listener proxyListener) Accept() (net.Conn, error) {
	select {
	case <-listener.proxy.context.Done():
		return nil, net.ErrClosed
	case conn := <-listener.proxy.incoming:
		return conn, nil
	}
}

func (listener proxyListener) Addr() net.Addr {
	return &net.UnixAddr{Name: "private browser pipe", Net: "pipe"}
}

func (listener proxyListener) Close() error {
	listener.proxy.cancel()
	return nil
}

type proxyServerConn struct {
	net.Conn
	release func()
	stop    func() bool
	once    sync.Once
}

func (conn *proxyServerConn) Close() error {
	conn.once.Do(func() {
		if conn.stop != nil {
			conn.stop()
		}
		conn.release()
	})
	return conn.Conn.Close()
}
