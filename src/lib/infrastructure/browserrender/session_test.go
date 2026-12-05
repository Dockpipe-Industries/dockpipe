package browserrender

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	browsercontract "dockpipe/src/lib/domain/browser"
	contract "dockpipe/src/lib/domain/remote"
)

func TestBrowserViewFitsSignedRelayFrames(t *testing.T) {
	original := View{Ready: true, Image: bytes.Repeat([]byte("frame"), 40_000), Width: 960, Height: 600}
	var writer relaySizedWriter
	if err := writeMessage(&writer, maxReply, original); err != nil {
		t.Fatal(err)
	}
	var result View
	if err := readMessage(&writer, maxReply, &result); err != nil || !bytes.Equal(result.Image, original.Image) {
		t.Fatalf("large view did not round-trip: %v", err)
	}
}

func TestSessionKeepsConnectionAfterOversizedCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	client, renderer := net.Pipe()
	defer renderer.Close()
	session := &Session{control: client, cancel: cancel, context: ctx}
	defer session.Close()

	if _, err := session.Run(ctx, Command{Kind: "input", Text: strings.Repeat("x", maxCommand)}); err == nil {
		t.Fatal("oversized command passed validation")
	}
	reply := make(chan error, 1)
	go func() {
		var command Command
		err := readMessage(renderer, maxCommand, &command)
		if err == nil && command.Kind == "tabs" {
			err = writeMessage(renderer, maxReply, View{Ready: true})
		}
		reply <- err
	}()
	view, err := session.Run(ctx, Command{Kind: "tabs"})
	if err != nil || !view.Ready {
		t.Fatalf("retry on the same session: %+v, %v", view, err)
	}
	if err := <-reply; err != nil {
		t.Fatal(err)
	}
}

func TestOpenConnectionCancelsWhileWaitingForGreeting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client, renderer := net.Pipe()
	defer client.Close()
	defer renderer.Close()
	_ = renderer.SetReadDeadline(time.Now().Add(2 * time.Second))

	result := make(chan error, 1)
	go func() {
		_, err := openConnection(ctx, func(context.Context, string) (net.Conn, error) {
			return client, nil
		}, "renderer.test", hello{}, "control")
		result <- err
	}()

	var greeting hello
	if err := readMessage(renderer, maxCommand, &greeting); err != nil {
		t.Fatal(err)
	}
	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("greeting returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("greeting did not stop after cancellation")
	}
}

type relaySizedWriter struct {
	bytes.Buffer
}

func (writer *relaySizedWriter) Write(data []byte) (int, error) {
	if len(data) > contract.MaxNetworkFrame {
		return 0, errors.New("write exceeds the signed relay frame limit")
	}
	return writer.Buffer.Write(data)
}

func TestAuthenticatedRendererRequiresCredentialBeforeStarting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var listenerConfig net.ListenConfig
	listener, err := listenerConfig.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()

	const secret = "fixture-renderer-authentication-key-000000"
	var starts atomic.Int32
	served := make(chan error, 1)
	go func() {
		served <- ServeAuthenticatedRenderer(ctx, listener, 8, 8, secret, func(_ context.Context, dial ProxyDial, width, height int) (Engine, error) {
			starts.Add(1)
			return &fixtureEngine{dial: dial, closed: make(chan struct{}), width: width, height: height}, nil
		})
	}()

	dial := func(ctx context.Context, address string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp4", address)
	}
	if session, err := OpenSession(ctx, address, 0, 0, dial); err == nil {
		session.Close()
		t.Fatal("unauthenticated renderer session was accepted")
	}
	if session, err := OpenAuthenticatedSession(ctx, address, 0, 0, strings.Repeat("x", len(secret)), dial); err == nil {
		session.Close()
		t.Fatal("renderer session with wrong credential was accepted")
	}
	if starts.Load() != 0 {
		t.Fatal("an unauthorized browser engine was started")
	}

	session, err := OpenAuthenticatedSession(ctx, address, 0, 0, secret, dial)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	view, err := session.Run(ctx, Command{Kind: "viewport"})
	if err != nil || !view.Ready || starts.Load() != 1 {
		t.Fatalf("authorized renderer did not become ready: %+v, %v", view, err)
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("renderer did not stop after cancellation")
	}
}

func TestRendererSessionPreservesDestinationPolicy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	var visits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		visits.Add(1)
		_, _ = io.WriteString(writer, "authorized renderer content")
	}))
	defer origin.Close()
	var deniedVisits atomic.Int32
	deniedOrigin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		deniedVisits.Add(1)
		_, _ = io.WriteString(writer, "unapproved renderer content")
	}))
	defer deniedOrigin.Close()
	site, err := url.Parse(origin.URL)
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedEngine := make(chan struct{})
	served := make(chan error, 1)
	go func() {
		served <- ServeRenderer(ctx, listener, 8, 8, func(_ context.Context, dial ProxyDial, width, height int) (Engine, error) {
			return &fixtureEngine{dial: dial, closed: closedEngine, width: width, height: height}, nil
		})
	}()

	rendererAddress := listener.Addr().String()
	session, err := OpenSession(ctx, rendererAddress, 0, 0, func(ctx context.Context, address string) (net.Conn, error) {
		if address != site.Host && address != rendererAddress {
			return nil, errors.New("destination denied")
		}
		var dialer net.Dialer
		connection, err := dialer.DialContext(ctx, "tcp", address)
		if err == nil {
			// A broker WebSocket relay closes when its dial context ends.
			context.AfterFunc(ctx, func() { _ = connection.Close() })
		}
		return connection, err
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := session.Run(ctx, Command{Kind: "navigate", Address: origin.URL})
	if err != nil || !result.Ready || len(result.Image) == 0 || visits.Load() != 1 {
		t.Fatalf("authorized view was not delivered: ready=%v visits=%d err=%v", result.Ready, visits.Load(), err)
	}
	originalImage := result.Image
	result, err = session.Run(ctx, Command{Kind: "view"})
	if err != nil || !result.Ready || len(result.Image) != 0 {
		t.Fatalf("identical image was sent again: ready=%v err=%v", result.Ready, err)
	}
	result, err = session.Run(ctx, Command{Kind: "capture"})
	if err != nil || !result.Ready || !bytes.Equal(result.Image, originalImage) || visits.Load() != 1 {
		t.Fatalf("full capture did not return the existing frame: ready=%v visits=%d err=%v",
			result.Ready, visits.Load(), err)
	}
	result, err = session.Run(ctx, Command{Kind: "view"})
	if err != nil || !result.Ready || len(result.Image) != 0 {
		t.Fatalf("ordinary view no longer suppresses duplicate frames: ready=%v err=%v", result.Ready, err)
	}
	result, err = session.Run(ctx, Command{Kind: "tap", X: 2, Y: 3})
	if err != nil || !result.Ready || result.Editor != "" {
		t.Fatalf("legacy client received adaptive fields: editor=%q err=%v", result.Editor, err)
	}
	result, err = session.Run(ctx, Command{Kind: "adaptive"})
	if err != nil || !result.Adaptive {
		t.Fatalf("adaptive negotiation failed: %v", err)
	}
	result, err = session.Run(ctx, Command{Kind: "resize", Width: maxViewportWidth + 1, Height: 8})
	if err != nil || result.Ready || result.Message == "" {
		t.Fatalf("out-of-bounds resize was accepted: ready=%v err=%v", result.Ready, err)
	}
	result, err = session.Run(ctx, Command{Kind: "resize", Width: 18, Height: 8})
	if err != nil || !result.Ready || result.Width != 18 || result.Height != 8 {
		t.Fatalf("resized frame was not delivered: %dx%d err=%v", result.Width, result.Height, err)
	}
	result, err = session.Run(ctx, Command{Kind: "tap", X: 16, Y: 3})
	if err != nil || !result.Ready || result.Editor != "text" {
		t.Fatalf("tap within the resized viewport did not report focus: editor=%q err=%v", result.Editor, err)
	}
	result, err = session.Run(ctx, Command{Kind: "navigate", Address: deniedOrigin.URL})
	if err != nil || result.Ready || visits.Load() != 1 || deniedVisits.Load() != 0 {
		t.Fatalf("denied navigation was not isolated: ready=%v allowed=%d denied=%d err=%v", result.Ready, visits.Load(), deniedVisits.Load(), err)
	}
	session.Close()
	select {
	case <-closedEngine:
	case <-ctx.Done():
		t.Fatal("renderer did not stop after the session closed")
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

type fixtureEngine struct {
	dial   ProxyDial
	closed chan struct{}
	width  int
	height int
}

func (engine *fixtureEngine) Navigate(ctx context.Context, address string) error {
	transport := &http.Transport{
		Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: "private-proxy"}),
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return engine.dial(ctx)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4096))
	if err != nil || response.StatusCode != http.StatusOK || !strings.Contains(string(body), "authorized renderer content") {
		return errors.New("fixture page unavailable")
	}
	return nil
}

func (engine *fixtureEngine) Capture(context.Context) ([]byte, error) {
	frame := image.NewRGBA(image.Rect(0, 0, engine.width, engine.height))
	var encoded bytes.Buffer
	err := png.Encode(&encoded, frame)
	return encoded.Bytes(), err
}

func (engine *fixtureEngine) Input(context.Context, Action) error {
	return nil
}

func (engine *fixtureEngine) Resize(_ context.Context, width, height int) error {
	engine.width, engine.height = width, height
	return nil
}

func (engine *fixtureEngine) EditingHint(context.Context) string {
	return "text"
}

func (engine *fixtureEngine) Location(context.Context) (string, error) {
	return "", nil
}

func (engine *fixtureEngine) Close() error {
	close(engine.closed)
	return nil
}

func TestSessionAcceptsFilteredSnapshotWithTruncatedLabel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	client, renderer := net.Pipe()
	defer renderer.Close()
	session := &Session{control: client, cancel: cancel, context: ctx}
	defer session.Close()

	displayLabel := strings.Repeat("é", maxSemanticName/len("é"))
	reply := make(chan error, 1)
	go func() {
		var request Command
		if err := readMessage(renderer, maxCommand, &request); err != nil {
			reply <- err
			return
		}
		snapshot := SemanticSnapshot{ID: 1, Elements: []SemanticElement{
			{Ref: 1, Role: "button", Name: displayLabel},
		}}
		reply <- writeMessage(renderer, maxReply, View{Ready: true, Snapshot: &snapshot})
	}()

	command := Command{Kind: "snapshot", SnapshotFilter: &browsercontract.SnapshotFilter{
		Role: "Button", NameContains: "Save changes", Limit: 1,
	}}
	view, err := session.Run(ctx, command)
	if err != nil {
		t.Fatalf("renderer result with a bounded label closed the session: %v", err)
	}
	if view.Snapshot == nil || len(view.Snapshot.Elements) != 1 || view.Snapshot.Elements[0].Name != displayLabel {
		t.Fatalf("unexpected filtered snapshot: %+v", view.Snapshot)
	}
	if err := <-reply; err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatalf("session closed after accepting the snapshot: %v", ctx.Err())
	}
}
