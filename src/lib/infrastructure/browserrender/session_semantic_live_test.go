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
	"slices"
	"testing"
	"time"
)

func TestBrowserSemanticLiveForm(t *testing.T) {
	chromium := os.Getenv("DOCKPIPE_TEST_CHROMIUM")
	if chromium == "" {
		t.Skip("set DOCKPIPE_TEST_CHROMIUM to an installed Chromium executable")
	}

	submitted := make(chan url.Values, 1)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil {
				http.Error(w, "invalid form", http.StatusBadRequest)
				return
			}
			select {
			case submitted <- r.PostForm:
			default:
			}
			_, _ = io.WriteString(w, "<p>Received</p>")
			return
		}
		_, _ = io.WriteString(w, `<!doctype html><form method="post">
			<label for="message">Message</label><input id="message" name="message" value="clear me">
			<label for="moves">Moves focus</label>
			<input id="moves" onbeforeinput="document.getElementById('message').focus()">
			<button type="button" id="check-message">Check message</button>
			<div id="shadow-message"></div><input type="hidden" id="shadow-value" name="shadow">
			<label for="delivery">Delivery</label>
			<select id="delivery" name="delivery"><option value="slow">Standard</option>
				<option value="fast">Express</option><option value="blocked" disabled>Unavailable</option></select>
			<label for="rerouted">Rerouted delivery</label>
			<select id="rerouted"><option>Standard</option><option>Express</option></select>
			<label><input type="checkbox" name="confirmed" value="yes">Confirm delivery</label>
			<div role="button" tabindex="0" aria-label="Outer control" style="width: max-content">
				<a href="#nested">Nested link</a>
			</div>
			<button type="submit" id="submit">Submit message</button></form>
			<script>
				const shadow = document.getElementById("shadow-message").attachShadow({mode: "closed"});
				shadow.innerHTML = '<div role="textbox" aria-label="Shadow message" contenteditable="true"><span>prefix replace suffix</span></div>';
				const editor = shadow.querySelector("[contenteditable]");
				editor.onfocus = () => {
					const text = editor.firstChild.firstChild;
					shadow.getSelection().setBaseAndExtent(text, 7, text, 14);
				};
				editor.oninput = () => document.getElementById("shadow-value").value = editor.textContent;

				const submit = document.getElementById("submit");
				let contents = submit.firstChild;
				for (let depth = 0; depth < 10; depth++) {
					const wrapper = document.createElement("span");
					contents.replaceWith(wrapper);
					wrapper.append(contents);
					contents = wrapper;
				}

				document.getElementById("check-message").onclick = function () {
					this.textContent = document.getElementById("message").value === "clear me"
						? "Message unchanged" : "Message changed";
				};
				document.getElementById("delivery").oninput = function () {
					const selected = this.selectedOptions[0];
					this.prepend(selected);
					selected.selected = true;
				};
				document.getElementById("rerouted").oninput = function () {
					this.append(this.options[0]);
					this.selectedIndex = 1;
				};
			</script>`)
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
	checkMessage, err := waitSemanticElement(ctx, session, "button", "Check message")
	if err != nil {
		t.Fatal(err)
	}
	checkMessage.Kind = "element-click"
	view, err = session.Run(ctx, checkMessage)
	if err != nil || !view.Ready {
		t.Fatalf("check message: %v (%s)", err, view.Message)
	}
	messageCheck, err := session.Run(ctx, Command{Kind: "snapshot"})
	if err != nil || !messageCheck.Ready || messageCheck.Snapshot == nil {
		t.Fatalf("message check snapshot: %+v, %v", messageCheck, err)
	}
	if !slices.ContainsFunc(messageCheck.Snapshot.Elements, func(element SemanticElement) bool {
		return element.Role == "button" && element.Name == "Message unchanged"
	}) {
		t.Fatal("typing after focus moved changed the Message field")
	}

	field, err := waitSemanticElement(ctx, session, "textbox", "Message")
	if err != nil {
		t.Fatal(err)
	}
	view, err = session.Run(ctx, Command{Kind: "element-clear", SnapshotID: field.SnapshotID, ElementRef: field.ElementRef})
	if err != nil || !view.Ready {
		t.Fatalf("clear: %v (%s)", err, view.Message)
	}
	field, err = waitSemanticElement(ctx, session, "textbox", "Message")
	if err != nil {
		t.Fatal(err)
	}
	view, err = session.Run(ctx, Command{Kind: "element-type", SnapshotID: field.SnapshotID, ElementRef: field.ElementRef, Text: "semantic fixture"})
	if err != nil || !view.Ready {
		t.Fatalf("type: %v (%s)", err, view.Message)
	}

	shadowField, err := waitSemanticElement(ctx, session, "textbox", "Shadow message")
	if err != nil {
		t.Fatal(err)
	}
	shadowField.Kind, shadowField.Text = "element-type", "inside"
	view, err = session.Run(ctx, shadowField)
	if err != nil || !view.Ready {
		t.Fatalf("type in a closed shadow root: %v (%s)", err, view.Message)
	}

	delivery, err := waitSemanticElement(ctx, session, "combobox", "Delivery")
	if err != nil {
		t.Fatal(err)
	}
	delivery.Kind, delivery.Option = "element-select", "Unavailable"
	view, err = session.Run(ctx, delivery)
	if err != nil || view.Ready {
		t.Fatalf("disabled option was selectable: %+v, %v", view, err)
	}
	delivery, err = waitSemanticElement(ctx, session, "combobox", "Delivery")
	if err != nil {
		t.Fatal(err)
	}
	delivery.Kind, delivery.Option = "element-select", "Express"
	view, err = session.Run(ctx, delivery)
	if err != nil || !view.Ready {
		t.Fatalf("select after option reordered: %v (%s)", err, view.Message)
	}
	rerouted, err := waitSemanticElement(ctx, session, "combobox", "Rerouted delivery")
	if err != nil {
		t.Fatal(err)
	}
	rerouted.Kind, rerouted.Option = "element-select", "Express"
	view, err = session.Run(ctx, rerouted)
	if err != nil || view.Ready {
		t.Fatalf("select reported success after a different option was selected: %+v, %v", view, err)
	}

	for _, action := range []struct {
		kind  string
		state string
	}{{kind: "element-check", state: "false"}, {kind: "element-uncheck", state: "true"}, {kind: "element-check", state: "false"}} {
		controls, err := session.Run(ctx, Command{Kind: "snapshot-controls"})
		if err != nil || !controls.Ready || controls.Snapshot == nil {
			t.Fatalf("control snapshot: %+v, %v", controls, err)
		}
		var check SemanticElement
		for _, element := range controls.Snapshot.Elements {
			if element.Role == "checkbox" && element.Name == "Confirm delivery" {
				check = element
			}
		}
		if check.Ref == 0 || check.Checked != action.state {
			t.Fatalf("unexpected checkbox state before %s: %+v", action.kind, check)
		}
		result, err := session.Run(ctx, Command{Kind: action.kind, SnapshotID: controls.Snapshot.ID, ElementRef: check.Ref})
		if err != nil || !result.Ready {
			t.Fatalf("%s: %v (%s)", action.kind, err, result.Message)
		}
	}
	outer, err := waitSemanticElement(ctx, session, "button", "Outer control")
	if err != nil {
		t.Fatal(err)
	}
	outer.Kind = "element-click"
	view, err = session.Run(ctx, outer)
	if err != nil || view.Ready {
		t.Fatalf("a click on the outer control reached its nested link: %+v, %v", view, err)
	}

	button, err := waitSemanticElement(ctx, session, "button", "Submit message")
	if err != nil {
		t.Fatal(err)
	}
	view, err = session.Run(ctx, Command{Kind: "element-scroll", SnapshotID: button.SnapshotID, ElementRef: button.ElementRef})
	if err != nil || !view.Ready {
		t.Fatalf("scroll: %v (%s)", err, view.Message)
	}
	button, err = waitSemanticElement(ctx, session, "button", "Submit message")
	if err != nil {
		t.Fatal(err)
	}
	view, err = session.Run(ctx, Command{Kind: "element-click", SnapshotID: button.SnapshotID, ElementRef: button.ElementRef})
	if err != nil || !view.Ready {
		t.Fatalf("click: %v (%s)", err, view.Message)
	}

	select {
	case values := <-submitted:
		if values.Get("message") != "semantic fixture" || values.Get("shadow") != "prefix inside suffix" ||
			values.Get("delivery") != "fast" || values.Get("confirmed") != "yes" {
			t.Fatalf("unexpected submitted form: %+v", values)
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
