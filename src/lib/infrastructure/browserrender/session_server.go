package browserrender

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"sync"
	"time"
	"unicode/utf8"

	browsercontract "dockpipe/src/lib/domain/browser"
)

type StartRenderer func(context.Context, ProxyDial, int, int) (Engine, error)

var errRendererViewportLost = errors.New("the browser viewport could not be restored")

type Renderer struct {
	start      StartRenderer
	width      int
	height     int
	mutex      sync.Mutex
	pending    map[string]pendingRenderer
	sessions   chan struct{}
	credential string
}

type pendingRenderer struct {
	ctx  context.Context
	link chan net.Conn
}

// MaxRendererSessions bounds simultaneous isolated Chromium sessions per renderer.
const MaxRendererSessions = 2

func ServeRenderer(ctx context.Context, listener net.Listener, width, height int, start StartRenderer) error {
	return serveRenderer(ctx, listener, width, height, "", start)
}

// ServeAuthenticatedRenderer requires a process-owned credential in addition
// to the per-session secret that associates the two browser streams.
func ServeAuthenticatedRenderer(ctx context.Context, listener net.Listener, width, height int, credential string, start StartRenderer) error {
	if len(credential) < 32 {
		return errors.New("browser renderer credential is too short")
	}
	return serveRenderer(ctx, listener, width, height, credential, start)
}

func serveRenderer(ctx context.Context, listener net.Listener, width, height int, credential string, start StartRenderer) error {
	if width < 1 || width > 1280 || height < 1 || height > 800 || start == nil {
		return errors.New("invalid browser renderer configuration")
	}
	server := &Renderer{start: start, width: width, height: height, pending: make(map[string]pendingRenderer),
		sessions: make(chan struct{}, MaxRendererSessions), credential: credential}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	// Two paired sessions, with bounded room for pending attachments.
	slots := make(chan struct{}, 8)
	var active sync.WaitGroup
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		active.Wait()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
			active.Add(1)
			go func() {
				defer active.Done()
				defer func() { <-slots }()
				server.accept(ctx, conn)
			}()
		default:
			_ = conn.Close()
		}
	}
}

func (server *Renderer) accept(ctx context.Context, conn net.Conn) {
	transferred := false
	defer func() {
		if !transferred {
			_ = conn.Close()
		}
	}()

	_ = conn.SetDeadline(time.Now().Add(exchangeTimeout))
	var greeting hello
	if readMessage(conn, maxCommand, &greeting) != nil || !greeting.valid() {
		return
	}
	if server.credential != "" && subtle.ConstantTimeCompare([]byte(greeting.Credential), []byte(server.credential)) != 1 {
		return
	}
	if greeting.Role == "egress" {
		transferred = server.attach(ctx, greeting.Secret, conn)
		return
	}
	server.control(ctx, greeting, conn)
}

func (server *Renderer) attach(ctx context.Context, secret string, conn net.Conn) bool {
	server.mutex.Lock()
	pending, ok := server.pending[secret]
	if ok {
		delete(server.pending, secret)
	}
	server.mutex.Unlock()
	if !ok || pending.ctx.Err() != nil {
		return false
	}
	select {
	case pending.link <- conn:
		return true
	case <-pending.ctx.Done():
	case <-ctx.Done():
	}
	return false
}

func (server *Renderer) control(parent context.Context, greeting hello, control net.Conn) {
	select {
	case server.sessions <- struct{}{}:
		defer func() { <-server.sessions }()
	default:
		return
	}

	ctx, cancel := context.WithTimeout(parent, sessionLimit)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = control.Close() })
	defer stop()

	link := make(chan net.Conn)
	secret := greeting.Secret
	server.mutex.Lock()
	_, duplicate := server.pending[secret]
	if !duplicate {
		server.pending[secret] = pendingRenderer{ctx: ctx, link: link}
	}
	server.mutex.Unlock()
	if duplicate {
		return
	}
	defer func() {
		server.mutex.Lock()
		if pending, ok := server.pending[secret]; ok && pending.link == link {
			delete(server.pending, secret)
		}
		server.mutex.Unlock()
	}()

	_ = control.SetWriteDeadline(time.Now().Add(exchangeTimeout))
	if writeMessage(control, maxCommand, View{Ready: true}) != nil {
		return
	}
	attach := time.NewTimer(exchangeTimeout)
	defer attach.Stop()
	var egress net.Conn
	select {
	case egress = <-link:
	case <-attach.C:
		return
	case <-ctx.Done():
		return
	}
	defer egress.Close()
	_ = egress.SetWriteDeadline(time.Now().Add(exchangeTimeout))
	if writeMessage(egress, maxCommand, View{Ready: true}) != nil {
		return
	}
	_ = egress.SetDeadline(time.Time{})

	reverse, err := NewReverseDialer(egress)
	if err != nil {
		return
	}
	defer reverse.Close()

	proxy := newRendererProxy(ctx, reverse.Dial)
	defer proxy.Close()
	width, height := greeting.Width, greeting.Height
	if width == 0 {
		width, height = server.width, server.height
	}
	engine, err := server.start(ctx, proxy.Dial, width, height)
	if err != nil {
		_ = control.SetWriteDeadline(time.Now().Add(exchangeTimeout))
		_ = writeMessage(control, maxReply, View{Message: "The isolated browser could not start on this machine."})
		return
	}
	defer engine.Close()

	var previousFrame [sha256.Size]byte
	var pdf rendererPDF
	var screenshot rendererScreenshot
	adaptive, supportsAdaptive := engine.(interface {
		Resize(context.Context, int, int) error
		EditingHint(context.Context) string
	})
	adaptiveEnabled := false
	// Keep idle sessions available until their context ends. The action
	// client and renderer still bound command execution and reply writes.
	_ = control.SetReadDeadline(time.Time{})
	for {
		var request Command
		if readMessage(control, maxCommand, &request) != nil {
			return
		}
		call, stop := context.WithTimeout(ctx, 8*time.Second)
		var result View
		switch {
		case request.Kind == "capture-export":
			result = screenshot.capture(call, engine, width, height)
		case request.Kind == "capture-read":
			result = screenshot.read(request.ReadScreenshot)
		case request.Kind == "print":
			result = pdf.print(call, engine, request.Print)
		case request.Kind == "print-read":
			result = pdf.read(request.ReadPDF)
		case request.Kind == "adaptive":
			adaptiveEnabled = supportsAdaptive
			result = View{Ready: true, Adaptive: adaptiveEnabled}
		case request.Kind == "viewport":
			result = rendererViewport(width, height)
		case request.Kind == "viewport-resize" && supportsAdaptive, request.Kind == "resize" && adaptiveEnabled:
			newWidth, newHeight, err := (EngineConfig{Width: request.Width, Height: request.Height}).viewport()
			if err == nil && request.Width != 0 {
				err = adaptive.Resize(call, newWidth, newHeight)
			}
			if errors.Is(err, errRendererViewportLost) {
				stop()
				return
			}
			if err != nil || request.Width == 0 {
				result.Message = "The browser could not resize the page."
			} else {
				width, height = newWidth, newHeight
				if request.Kind == "viewport-resize" {
					result = rendererViewport(width, height)
				} else {
					result = renderCommand(call, engine, Command{Kind: "view"}, width, height)
				}
			}
		default:
			result = renderCommand(call, engine, request, width, height)
			if adaptiveEnabled && result.Ready && (request.Kind == "tap" || request.Kind == "key") {
				result.Editor = adaptive.EditingHint(call)
			}
		}
		stop()
		if len(result.Image) > 0 {
			fingerprint := sha256.Sum256(result.Image)
			if fingerprint == previousFrame && request.Kind == "view" {
				result.Image = nil
			}
			previousFrame = fingerprint
		}
		_ = control.SetWriteDeadline(time.Now().Add(exchangeTimeout))
		if writeMessage(control, maxReply, result) != nil {
			return
		}
	}
}

func rendererViewport(width, height int) View {
	return View{Ready: true, Viewport: &browsercontract.Viewport{Width: width, Height: height}}
}

func renderCommand(ctx context.Context, engine Engine, request Command, width, height int) View {
	if action, ok := navigationAction(request.Kind); ok {
		return renderNavigation(ctx, engine, action)
	}

	var err error
	switch request.Kind {
	case "navigation-go":
		return renderNavigationStart(ctx, engine, request.Address)
	case "navigation-history":
		return renderNavigationHistory(ctx, engine, request.HistoryCursor)
	case "find":
		return renderFindText(ctx, engine, request.Find)
	case "tab-list", "tab-open", "tab-select", "tab-close":
		return renderTabCommand(ctx, engine, request)
	case "snapshot", "snapshot-controls", "element-click", "element-type", "element-clear", "element-select", "element-check", "element-uncheck", "element-scroll":
		return renderSemanticCommand(ctx, engine, request)
	case "navigate":
		if !validAddress(request.Address) {
			return View{Message: "Enter an HTTP or HTTPS address without credentials."}
		}
		err = engine.Navigate(ctx, request.Address)
	case "tap", "scroll", "key", "text", "back", "forward", "reload":
		if len(request.Text) > 2048 || !utf8.ValidString(request.Text) || len(request.Key) > 20 ||
			request.X < 0 || request.X >= float64(width) || request.Y < 0 || request.Y >= float64(height) ||
			request.DeltaX < -2500 || request.DeltaX > 2500 || request.DeltaY < -2500 || request.DeltaY > 2500 {
			return View{Message: "The browser input is outside the supported bounds."}
		}
		err = engine.Input(ctx, Action{
			Kind: request.Kind, X: request.X, Y: request.Y, DeltaX: request.DeltaX, DeltaY: request.DeltaY,
			Key: request.Key, Text: request.Text,
		})
	case "view", "capture":
	default:
		return View{Message: "Unsupported browser action."}
	}
	if err != nil {
		return View{Message: "The browser could not complete that action."}
	}
	image, err := engine.Capture(ctx)
	if err != nil || len(image) > maxImage {
		return View{Message: "The browser could not capture the page."}
	}
	address, _ := engine.Location(ctx)
	return View{Ready: true, Image: image, Width: width, Height: height, Address: address}
}
