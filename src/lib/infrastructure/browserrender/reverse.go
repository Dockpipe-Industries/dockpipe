package browserrender

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"dockpipe/src/lib/domain/remote"
)

const (
	// Match the signed relay's per-node stream and frame budgets. CONNECT
	// needs only an authority and ordinary HTTP/2 protocol headers.
	reverseStreamLimit = remote.MaxNetworkNodeStreams
	reverseWindow      = remote.MaxNetworkFrame
	reverseHeaderLimit = 4 * 1024

	// The signed relay permits a 10-second attachment and a 15-second ready
	// exchange. Leave the remaining time for the broker ticket and CONNECT.
	reverseDialTimeout = 30 * time.Second
)

func reverseHTTP2Config() *http.HTTP2Config {
	return &http.HTTP2Config{
		MaxConcurrentStreams:          reverseStreamLimit,
		MaxReadFrameSize:              16 * 1024, // Leave room for HTTP/2 overhead in each signed relay frame.
		MaxReceiveBufferPerConnection: reverseStreamLimit * reverseWindow,
		MaxReceiveBufferPerStream:     reverseWindow,
		SendPingTimeout:               reverseDialTimeout,
		WriteByteTimeout:              reverseDialTimeout,
	}
}

func reverseProtocols() *http.Protocols {
	protocols := &http.Protocols{}
	protocols.SetUnencryptedHTTP2(true)
	return protocols
}

// ServeReverseDials takes ownership of a dedicated authenticated relay connection.
// dial is the only destination authority. Its context is canceled when the
// individual stream ends, including when the relay disconnects.
func ServeReverseDials(ctx context.Context, conn net.Conn, dial func(context.Context, string) (net.Conn, error)) error {
	if conn == nil {
		return errors.New("reverse TCP relay connection is required")
	}
	defer conn.Close()

	if dial == nil {
		return errors.New("reverse TCP dial authorization is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	listener := &reverseRelayListener{Conn: conn, done: make(chan struct{})}
	server := &http.Server{
		Protocols:         reverseProtocols(),
		HTTP2:             reverseHTTP2Config(),
		MaxHeaderBytes:    reverseHeaderLimit,
		ReadHeaderTimeout: exchangeTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateClosed {
				close(listener.done)
			}
		},
		Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			serveReverseStream(writer, request, dial)
		}),
	}
	if err := server.Serve(listener); !errors.Is(err, net.ErrClosed) {
		return err
	}
	return ctx.Err()
}

// Serve stays attached to the relay until net/http finishes the sole connection.
type reverseRelayListener struct {
	net.Conn
	accepted bool
	done     chan struct{}
}

func (listener *reverseRelayListener) Accept() (net.Conn, error) {
	if listener.accepted {
		<-listener.done
		return nil, net.ErrClosed
	}
	listener.accepted = true

	// The relay already owns any outer TLS session. HTTP/2 begins at its preface.
	return struct{ net.Conn }{listener.Conn}, nil
}

func (listener *reverseRelayListener) Addr() net.Addr {
	return listener.LocalAddr()
}

func serveReverseStream(writer http.ResponseWriter, request *http.Request, dial func(context.Context, string) (net.Conn, error)) {
	if request.Method != http.MethodConnect || request.URL.Path != "" || request.Header.Get(":protocol") != "" {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if remote.ValidateNetworkAddress(request.Host) != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()

	deadline := time.AfterFunc(reverseDialTimeout, cancel)
	upstream, err := dial(ctx, request.Host)
	connectedInTime := deadline.Stop()
	if upstream != nil {
		defer upstream.Close()
	}
	if !connectedInTime || ctx.Err() != nil || err != nil || upstream == nil {
		writer.WriteHeader(http.StatusBadGateway)
		return
	}

	stop := context.AfterFunc(ctx, func() { _ = upstream.Close() })
	defer stop()

	controller := http.NewResponseController(writer)
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(http.StatusOK)
	if controller.Flush() != nil {
		return
	}

	uploadDone := make(chan struct{})
	go func() {
		defer close(uploadDone)
		if _, err := io.Copy(upstream, request.Body); err != nil {
			_ = upstream.Close()
		}
	}()

	// Keep the binary response type and streaming writes on the same writer.
	download := reverseResponseWriter(func(payload []byte) (int, error) {
		written, err := writer.Write(payload)
		if err != nil {
			return written, err
		}
		return written, controller.Flush()
	})
	_, downloadErr := io.Copy(download, upstream)
	_ = request.Body.Close()
	_ = upstream.Close()
	<-uploadDone
	if downloadErr != nil && ctx.Err() == nil {
		panic(http.ErrAbortHandler)
	}
}

type reverseResponseWriter func([]byte) (int, error)

func (write reverseResponseWriter) Write(payload []byte) (int, error) {
	return write(payload)
}

// ReverseDialer multiplexes TCP streams over one authenticated relay connection.
type ReverseDialer struct {
	session *http.ClientConn
	ctx     context.Context
	cancel  context.CancelFunc
	active  chan struct{}
}

// NewReverseDialer takes ownership of conn. Every subsequent dial uses this
// exact connection, including after a failed CONNECT.
func NewReverseDialer(conn net.Conn) (*ReverseDialer, error) {
	if conn == nil {
		return nil, errors.New("reverse TCP relay connection is required")
	}

	transport := &http.Transport{
		Protocols:              reverseProtocols(),
		HTTP2:                  reverseHTTP2Config(),
		DisableCompression:     true,
		MaxResponseHeaderBytes: reverseHeaderLimit,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return conn, nil
		},
	}

	// NewClientConn dials once through the supplied relay and bypasses the pool.
	session, err := transport.NewClientConn(context.Background(), "http", "relay:0")
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &ReverseDialer{
		session: session,
		ctx:     ctx,
		cancel:  cancel,
		active:  make(chan struct{}, reverseStreamLimit),
	}, nil
}

// Close closes the relay and interrupts all associated streams.
func (dialer *ReverseDialer) Close() error {
	dialer.cancel()
	return dialer.session.Close()
}

// Dial requests an authorized TCP stream. Like net.Dialer, ctx controls its
// establishment. After success the returned connection owns the stream.
func (dialer *ReverseDialer) Dial(ctx context.Context, address string) (net.Conn, error) {
	if err := remote.ValidateNetworkAddress(address); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dialer.ctx.Err() != nil {
		return nil, net.ErrClosed
	}

	select {
	case dialer.active <- struct{}{}:
	default:
		return nil, errors.New("reverse TCP relay stream limit reached")
	}

	connectCtx, cancelConnect := context.WithTimeout(ctx, reverseDialTimeout)
	defer cancelConnect()

	streamCtx, cancelStream := context.WithCancel(dialer.ctx)
	stopDial := context.AfterFunc(connectCtx, cancelStream)
	defer stopDial()

	send, requestBody := net.Pipe()
	request := (&http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Scheme: "https", Host: address},
		Host:   address,
		Header: make(http.Header),
		Body:   requestBody,
	}).WithContext(streamCtx)

	response, err := dialer.session.RoundTrip(request)
	if !stopDial() || connectCtx.Err() != nil {
		err = connectCtx.Err()
	} else if dialer.ctx.Err() != nil {
		err = net.ErrClosed
	}
	if err == nil && response.StatusCode != http.StatusOK {
		err = fmt.Errorf("reverse TCP dial rejected with HTTP status %d", response.StatusCode)
	}
	if err != nil {
		cancelStream()
		_ = requestBody.Close()
		_ = send.Close()
		if response != nil {
			_ = response.Body.Close()
		}
		<-dialer.active
		return nil, err
	}

	receive, responseSink := net.Pipe()
	stream := &reverseConn{send: send, receive: receive, cancel: cancelStream}
	stopStream := context.AfterFunc(streamCtx, func() { _ = stream.Close() })

	go func() {
		defer func() { <-dialer.active }()
		defer cancelStream()
		defer stopStream()
		defer send.Close()
		defer response.Body.Close()
		defer responseSink.Close()

		_, stream.readErr = io.Copy(responseSink, response.Body)
	}()

	return stream, nil
}

// The two in-memory connections give each HTTP/2 stream its own resettable
// socket deadlines. Closing the request body cannot discard response bytes.
type reverseConn struct {
	send    net.Conn
	receive net.Conn
	cancel  context.CancelFunc
	readErr error // Published by closing the response side of receive.
}

func (stream *reverseConn) Read(payload []byte) (int, error) {
	read, err := stream.receive.Read(payload)
	if err == io.EOF && stream.readErr != nil {
		return read, stream.readErr
	}
	return read, err
}

func (stream *reverseConn) Write(payload []byte) (int, error) {
	return stream.send.Write(payload)
}

func (stream *reverseConn) Close() error {
	stream.cancel()
	_ = stream.send.Close()
	return stream.receive.Close()
}

func (stream *reverseConn) LocalAddr() net.Addr {
	return stream.send.LocalAddr()
}

func (stream *reverseConn) RemoteAddr() net.Addr {
	return stream.send.RemoteAddr()
}

func (stream *reverseConn) SetDeadline(deadline time.Time) error {
	return errors.Join(stream.SetReadDeadline(deadline), stream.SetWriteDeadline(deadline))
}

func (stream *reverseConn) SetReadDeadline(deadline time.Time) error {
	return stream.receive.SetReadDeadline(deadline)
}

func (stream *reverseConn) SetWriteDeadline(deadline time.Time) error {
	return stream.send.SetWriteDeadline(deadline)
}
