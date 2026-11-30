package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

type terminalTestTransport func(*http.Request) (*http.Response, error)

func (transport terminalTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestMobileTerminalPreservesCursorAndReadsWithoutRenewingUnacknowledgedInput(t *testing.T) {
	target := contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation")}
	epoch := remote.Hash("epoch")
	var reference contract.TerminalReference
	steps := []string{
		"/v1/terminal-open", "/v1/terminal-pulse", "/v1/terminal-input", "/v1/terminal-read",
		"/v1/terminal-input", "/v1/terminal-resize", "/v1/terminal-close", "/v1/terminal-release",
	}
	next := 0
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		if next >= len(steps) || request.URL.Path != steps[next] {
			t.Fatalf("unexpected terminal operation %s at step %d", request.URL.Path, next)
		}
		step := next
		next++
		decoder := json.NewDecoder(request.Body)
		view := contract.TerminalView{Reference: reference, State: "running", End: 3}
		switch request.URL.Path {
		case "/v1/terminal-open":
			var input contract.TerminalOpen
			if err := decoder.Decode(&input); err != nil || input.Validate() != nil || input.Target != target ||
				input.Epoch != epoch || input.Root != "work" || input.Shell != "" || input.Container != "" {
				t.Fatalf("unexpected open %#v: %v", input, err)
			}
			reference = input.Reference()
			view = contract.TerminalView{Reference: reference, State: "queued"}
		case "/v1/terminal-pulse", "/v1/terminal-read":
			var input contract.TerminalRead
			if err := decoder.Decode(&input); err != nil || input.Reference != reference {
				t.Fatalf("unexpected read %#v: %v", input, err)
			}
			if step == 1 {
				if input.Cursor != 0 {
					t.Fatalf("first cursor = %d", input.Cursor)
				}
				view.Data, view.Cursor = []byte("$ "), 2
				view.End = 2
			} else {
				if input.Cursor != 2 {
					t.Fatalf("cursor after lost acknowledgement = %d", input.Cursor)
				}
				view.Data, view.Cursor, view.AckSequence = []byte("\n"), 3, 1
			}
		case "/v1/terminal-input":
			var input contract.TerminalInput
			if err := decoder.Decode(&input); err != nil || input.Reference != reference || input.Validate() != nil {
				t.Fatalf("unexpected input receipt: %v", err)
			}
			if step == 2 {
				if input.Sequence != 1 || string(input.Data) != "echo café\n" {
					t.Fatal("first input bytes or sequence changed")
				}
				return nil, io.ErrUnexpectedEOF
			}
			if input.Sequence != 2 || string(input.Data) != "exit\n" {
				t.Fatal("second input bytes or sequence changed")
			}
			view.AckSequence = 2
		case "/v1/terminal-resize":
			var input contract.TerminalResize
			if err := decoder.Decode(&input); err != nil || input.Reference != reference || input.Columns != 100 || input.Rows != 30 {
				t.Fatalf("unexpected resize %#v: %v", input, err)
			}
			view.AckSequence = 2
		case "/v1/terminal-close", "/v1/terminal-release":
			var input contract.TerminalReference
			if err := decoder.Decode(&input); err != nil || input != reference {
				t.Fatalf("unexpected close or release %#v: %v", input, err)
			}
			view.State, view.AckSequence = "closed", 2
		}
		return terminalFixtureResponse(t, view), nil
	})
	session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
	ctx := context.Background()
	terminal, view, err := session.OpenMobileTerminal(ctx, target, epoch, "work", 80, 24)
	if err != nil || terminal == nil || view.State != "queued" {
		t.Fatalf("open = %+v, %v", view, err)
	}
	if view, err = terminal.Poll(ctx); err != nil || view.Cursor != 2 || string(view.Data) != "$ " {
		t.Fatalf("first poll = %+v, %v", view, err)
	}
	if _, err = terminal.Input(ctx, []byte("echo café\n")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("lost input = %v", err)
	}
	if _, err = terminal.Input(ctx, []byte("exit\n")); err == nil {
		t.Fatal("a second line was accepted before acknowledgement")
	}
	if _, err = terminal.Resize(ctx, 100, 30); err == nil {
		t.Fatal("resize renewed the session while input was unacknowledged")
	}
	if view, err = terminal.Poll(ctx); err != nil || view.AckSequence != 1 || view.Cursor != 3 || string(view.Data) != "\n" {
		t.Fatalf("acknowledgement poll = %+v, %v", view, err)
	}
	if view, err = terminal.Input(ctx, []byte("exit\n")); err != nil || view.AckSequence != 2 || view.Cursor != 3 || len(view.Data) != 0 {
		t.Fatalf("second input = %+v, %v", view, err)
	}
	if _, err = terminal.Resize(ctx, 100, 30); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if view, err = terminal.Close(ctx); err != nil || view.State != "closed" || view.Cursor != 3 {
			t.Fatalf("close = %+v, %v", view, err)
		}
	}
	if next != len(steps) {
		t.Fatalf("ran %d terminal operations, want %d", next, len(steps))
	}
}

func TestMobileTerminalAmbiguousOpenClosesOriginalReference(t *testing.T) {
	target := contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation")}
	var reference contract.TerminalReference
	opened, closed, released := 0, 0, 0
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		decoder := json.NewDecoder(request.Body)
		switch request.URL.Path {
		case "/v1/terminal-open":
			opened++
			var input contract.TerminalOpen
			if err := decoder.Decode(&input); err != nil {
				t.Fatal(err)
			}
			reference = input.Reference()
			return nil, io.ErrUnexpectedEOF
		case "/v1/terminal-close", "/v1/terminal-release":
			var input contract.TerminalReference
			if err := decoder.Decode(&input); err != nil || input != reference || input.Validate() != nil {
				t.Fatalf("cleanup did not use the original terminal reference: %+v %v", input, err)
			}
			if request.URL.Path == "/v1/terminal-close" {
				closed++
			} else {
				released++
			}
		default:
			t.Fatalf("unexpected terminal request %s", request.URL.Path)
		}
		return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "closed"}), nil
	})
	session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
	terminal, _, err := session.OpenMobileTerminal(context.Background(), target, remote.Hash("epoch"), "work", 80, 24)
	if terminal != nil || !errors.Is(err, io.ErrUnexpectedEOF) || opened != 1 || closed != 1 || released != 1 {
		t.Fatalf("open calls %d, close calls %d, release calls %d, error %v", opened, closed, released, err)
	}
}

func terminalFixtureResponse(t *testing.T, view contract.TerminalView) *http.Response {
	t.Helper()
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}
}

func TestMobileTerminalRetriesOnlyReleaseAfterLostReply(t *testing.T) {
	reference := contract.TerminalReference{
		Schema: contract.TerminalVersion, ID: remote.Hash("terminal"), Epoch: remote.Hash("epoch"),
		Target: contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation")},
	}
	var releaseCalls int
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		var input contract.TerminalReference
		if request.URL.Path != "/v1/terminal-release" ||
			json.NewDecoder(request.Body).Decode(&input) != nil || input != reference {
			t.Fatalf("retry changed terminal cleanup: %s, %+v", request.URL.Path, input)
		}
		releaseCalls++
		if releaseCalls == 1 {
			return nil, io.ErrUnexpectedEOF
		}
		// Once an already-released record expires, the broker returns a
		// closed acknowledgement carrying only the original reference.
		return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "closed"}), nil
	})
	session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
	terminal := &MobileTerminal{
		session: session, reference: reference,
		last: contract.TerminalView{Reference: reference, State: "closed", End: 4},
	}
	if _, err := terminal.Close(t.Context()); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("lost release acknowledgement was treated as confirmed: %v", err)
	}
	for range 2 {
		if view, err := terminal.Close(t.Context()); err != nil || view.State != "closed" || view.End != 4 {
			t.Fatalf("closed reference could not finish its release: %+v, %v", view, err)
		}
	}
	if releaseCalls != 2 {
		t.Fatalf("issued %d release attempts, want 2", releaseCalls)
	}
}
