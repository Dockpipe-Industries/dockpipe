package browserrender

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image/png"
	"net"
	"strings"
	"sync"
	"time"
)

type DialDestination func(context.Context, string) (net.Conn, error)

type Session struct {
	control net.Conn
	cancel  context.CancelFunc
	context context.Context
	mutex   sync.Mutex
}

func OpenSession(parent context.Context, renderer string, width, height int, dial DialDestination) (*Session, error) {
	return openSession(parent, renderer, width, height, "", dial)
}

func OpenAuthenticatedSession(parent context.Context, renderer string, width, height int, credential string, dial DialDestination) (*Session, error) {
	if len(credential) < 32 {
		return nil, errors.New("browser renderer credential is too short")
	}
	return openSession(parent, renderer, width, height, credential, dial)
}

func openSession(parent context.Context, renderer string, width, height int, credential string, dial DialDestination) (*Session, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	connection, cancel := context.WithTimeout(parent, sessionLimit)
	base := hello{Schema: SessionVersion, Secret: hex.EncodeToString(key[:]), Credential: credential, Width: width, Height: height}

	control, err := openConnection(connection, dial, renderer, base, "control")
	if err != nil {
		cancel()
		return nil, err
	}
	egress, err := openConnection(connection, dial, renderer, base, "egress")
	if err != nil {
		cancel()
		_ = control.Close()
		return nil, err
	}

	session := &Session{control: control, cancel: cancel, context: connection}
	context.AfterFunc(connection, func() {
		_ = control.Close()
		_ = egress.Close()
	})
	go func() {
		defer cancel()
		_ = ServeReverseDials(connection, egress, func(ctx context.Context, address string) (net.Conn, error) {
			if address == renderer {
				return nil, errors.New("browser content cannot reach its renderer control endpoint")
			}
			return dial(ctx, address)
		})
	}()
	return session, nil
}

func openConnection(ctx context.Context, dial DialDestination, renderer string, greeting hello, role string) (net.Conn, error) {
	// A relayed connection stays bound to its dial context. Stop the
	// exchange timer after the handshake and keep the session as its parent.
	ctx, cancel := context.WithCancel(ctx)
	deadline := time.Now().Add(exchangeTimeout)
	timer := time.AfterFunc(time.Until(deadline), cancel)
	opened := false
	defer func() {
		timer.Stop()
		if !opened {
			cancel()
		}
	}()

	greeting.Role = role
	conn, err := dial(ctx, renderer)
	if err != nil {
		return nil, err
	}

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		return nil, err
	}
	var response View
	if err = writeMessage(conn, maxCommand, greeting); err == nil {
		err = readMessage(conn, maxCommand, &response)
	}
	if !timer.Stop() {
		_ = conn.Close()
		return nil, context.DeadlineExceeded
	}
	stop()
	if ctx.Err() != nil {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	if err != nil || !response.Ready {
		_ = conn.Close()
		return nil, errors.New("browser renderer did not accept the session")
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	opened = true
	return conn, nil
}

func (session *Session) Run(ctx context.Context, command Command) (View, error) {
	session.mutex.Lock()
	defer session.mutex.Unlock()

	var view View
	if err := ctx.Err(); err != nil {
		return view, err
	}
	data, err := encodeMessage(maxCommand, command)
	if err != nil {
		return view, err
	}

	stop := context.AfterFunc(ctx, session.Close)
	defer stop()
	if err := session.control.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		session.Close()
		return view, err
	}
	if err := writeEncodedMessage(session.control, data); err != nil {
		session.Close()
		return view, err
	}
	if err := readMessage(session.control, maxReply, &view); err != nil {
		session.Close()
		return view, err
	}
	if len(view.Image) > maxImage ||
		(len(view.Image) != 0 && (view.Width < 1 || view.Height < 1 || view.Width > 1280 || view.Height > 800)) {
		session.Close()
		return View{}, errors.New("browser renderer returned an oversized or invalid view")
	}
	if view.Snapshot != nil && (command.Kind != "snapshot" && command.Kind != "snapshot-controls" || !view.Ready || !validSemanticSnapshot(command, *view.Snapshot)) {
		session.Close()
		return View{}, errors.New("browser renderer returned an invalid semantic snapshot")
	}
	if (command.Kind == "snapshot" || command.Kind == "snapshot-controls") && view.Ready && view.Snapshot == nil {
		session.Close()
		return View{}, errors.New("browser renderer omitted its semantic snapshot")
	}
	startRequested := command.Kind == "navigation-go"
	if view.NavigationStart != nil {
		if !startRequested || !view.Ready || view.NavigationStart.RequestedAddress != command.Address ||
			!validAddress(view.NavigationStart.RequestedAddress) {
			session.Close()
			return View{}, errors.New("browser renderer returned an invalid navigation start")
		}
	} else if startRequested && view.Ready {
		session.Close()
		return View{}, errors.New("browser renderer omitted its navigation start")
	}
	_, navigation := navigationAction(command.Kind)
	if view.Navigation != nil {
		if !navigation || !view.Ready || view.Navigation.Address != "" && !validAddress(view.Navigation.Address) {
			session.Close()
			return View{}, errors.New("browser renderer returned invalid navigation state")
		}
	} else if navigation && view.Ready {
		session.Close()
		return View{}, errors.New("browser renderer omitted its navigation state")
	}
	historyRequested := command.Kind == "navigation-history"
	if view.History != nil {
		if !historyRequested || !view.Ready || !validNavigationHistory(*view.History) {
			session.Close()
			return View{}, errors.New("browser renderer returned invalid tab history")
		}
	} else if historyRequested && view.Ready {
		session.Close()
		return View{}, errors.New("browser renderer omitted its tab history")
	}
	viewportRequested := command.Kind == "viewport" || command.Kind == "viewport-resize"
	if view.Viewport != nil {
		viewport := view.Viewport
		if !viewportRequested || !view.Ready || viewport.Width < 1 || viewport.Width > maxViewportWidth ||
			viewport.Height < 1 || viewport.Height > maxViewportHeight ||
			(command.Kind == "viewport-resize" && (viewport.Width != command.Width || viewport.Height != command.Height)) {
			session.Close()
			return View{}, errors.New("browser renderer returned an invalid viewport")
		}
	} else if viewportRequested && view.Ready {
		session.Close()
		return View{}, errors.New("browser renderer omitted its viewport")
	}
	if !validScreenshotResult(command, view) {
		session.Close()
		return View{}, errors.New("browser renderer returned an invalid screenshot export")
	}
	if !validPrintResult(command, view) {
		session.Close()
		return View{}, errors.New("browser renderer returned an invalid PDF response")
	}
	if view.Address != "" && !validAddress(view.Address) {
		session.Close()
		return View{}, errors.New("browser renderer returned an invalid address")
	}
	if len(view.Image) != 0 {
		image, err := png.DecodeConfig(bytes.NewReader(view.Image))
		if err != nil || image.Width != view.Width || image.Height != view.Height {
			session.Close()
			return View{}, errors.New("browser renderer returned an invalid PNG frame")
		}
	}
	stop()
	if ctx.Err() != nil {
		session.Close()
		return View{}, ctx.Err()
	}
	return view, nil
}

func validSemanticSnapshot(command Command, snapshot SemanticSnapshot) bool {
	if !snapshot.Valid() {
		return false
	}
	filter := command.SnapshotFilter
	if filter == nil {
		return true
	}
	if !filter.Valid() || len(snapshot.Elements) > filter.ResultLimit() {
		return false
	}
	// The renderer filters the complete accessible name before bounding the
	// label sent over the wire. Only the role is available in full here.
	for _, element := range snapshot.Elements {
		if filter.Role != "" && !strings.EqualFold(element.Role, filter.Role) {
			return false
		}
	}
	return true
}

func (session *Session) OnClose(close func()) {
	context.AfterFunc(session.context, close)
}

func (session *Session) Close() {
	session.cancel()
	_ = session.control.Close()
}
