//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"
)

func TestBrowserSemanticLiveForm(t *testing.T) {
	chromium := os.Getenv("DOCKPIPE_TEST_CHROMIUM")
	if chromium == "" {
		t.Skip("set DOCKPIPE_TEST_CHROMIUM to an installed Chromium executable")
	}

	submitted := make(chan string, 1)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil {
				http.Error(w, "invalid form", http.StatusBadRequest)
				return
			}
			select {
			case submitted <- r.PostForm.Get("message"):
			default:
			}
			_, _ = io.WriteString(w, "<p>Received</p>")
			return
		}
		_, _ = io.WriteString(w, `<!doctype html><form method="post">
			<label for="message">Message</label><input id="message" name="message">
			<label for="moves">Moves focus</label>
			<input id="moves" onbeforeinput="document.getElementById('message').focus()">
			<button type="submit"><span>Submit message</span></button></form>`)
	}))
	defer origin.Close()
	site, err := url.Parse(origin.URL)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	renderer := listener.Addr().String()
	served := make(chan error, 1)
	started := make(chan error, 1)
	go func() {
		served <- ServeRenderer(ctx, listener, 480, 320, func(ctx context.Context, dial ProxyDial, w, h int) (Engine, error) {
			engine, err := StartEngine(ctx, EngineConfig{
				ChromiumPath: chromium, BubblewrapPath: "/usr/bin/bwrap", SocatPath: "/usr/bin/socat",
				Width: w, Height: h,
			}, dial)
			started <- err
			return engine, err
		})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})

	session, err := OpenSession(ctx, renderer, 480, 320, func(ctx context.Context, address string) (net.Conn, error) {
		if address != site.Host && address != renderer {
			return nil, errors.New("destination denied")
		}
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", address)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	view, err := session.Run(ctx, Command{Kind: "navigate", Address: origin.URL})
	select {
	case startErr := <-started:
		if startErr != nil {
			t.Fatal(startErr)
		}
	default:
	}
	if err != nil || !view.Ready {
		t.Fatalf("navigate: %v (%s)", err, view.Message)
	}

	focusMover, err := waitSemanticElement(ctx, session, "textbox", "Moves focus")
	if err != nil {
		t.Fatal(err)
	}
	view, err = session.Run(ctx, Command{
		Kind: "element-type", SnapshotID: focusMover.SnapshotID,
		ElementRef: focusMover.ElementRef, Text: "must not land in the other field",
	})
	if err != nil || view.Ready {
		t.Fatalf("typing continued after the page moved focus: %+v, %v", view, err)
	}

	field, err := waitSemanticElement(ctx, session, "textbox", "Message")
	if err != nil {
		t.Fatal(err)
	}
	view, err = session.Run(ctx, Command{Kind: "element-type", SnapshotID: field.SnapshotID, ElementRef: field.ElementRef, Text: "semantic fixture"})
	if err != nil || !view.Ready {
		t.Fatalf("type: %v (%s)", err, view.Message)
	}
	button, err := waitSemanticElement(ctx, session, "button", "Submit message")
	if err != nil {
		t.Fatal(err)
	}
	view, err = session.Run(ctx, Command{Kind: "element-click", SnapshotID: button.SnapshotID, ElementRef: button.ElementRef})
	if err != nil || !view.Ready {
		t.Fatalf("click: %v (%s)", err, view.Message)
	}

	select {
	case value := <-submitted:
		if value != "semantic fixture" {
			t.Fatalf("submitted %q instead of fixture text", value)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func waitSemanticElement(ctx context.Context, session *Session, role, name string) (Command, error) {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()

	for {
		view, err := session.Run(ctx, Command{Kind: "snapshot"})
		if err != nil {
			return Command{}, err
		}
		if view.Snapshot != nil {
			for _, element := range view.Snapshot.Elements {
				if element.Role == role && element.Name == name && element.Ref != 0 {
					return Command{SnapshotID: view.Snapshot.ID, ElementRef: element.Ref}, nil
				}
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return Command{}, fmt.Errorf("page never exposed %q %q: %w", role, name, ctx.Err())
		}
	}
}
