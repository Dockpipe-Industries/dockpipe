package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

type terminalTestTransport func(*http.Request) (*http.Response, error)

func (transport terminalTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestMobileTerminalPreservesCursorAndRenewsWhileInputIsUnconfirmed(t *testing.T) {
	target := contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation")}
	epoch := remote.Hash("epoch")
	var reference contract.TerminalReference
	steps := []string{
		"/v1/terminal-open", "/v1/terminal-pulse", "/v1/terminal-input", "/v1/terminal-pulse",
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
	if _, err = terminal.Input(ctx, []byte("echo café\n")); !errors.Is(err, io.ErrUnexpectedEOF) || IsTerminalInputNotSent(err) {
		t.Fatalf("lost input = %v", err)
	}
	if _, err = terminal.Input(ctx, []byte("exit\n")); !IsTerminalInputNotSent(err) {
		t.Fatalf("the locally rejected second line was not reported as unsent: %v", err)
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
	reference := mobileTerminalTestReference()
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

func TestMobileTerminalRetriesOriginalUnconfirmedInput(t *testing.T) {
	reference := mobileTerminalTestReference()
	calls := 0
	var pulses int
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/terminal-pulse" {
			var pulse contract.TerminalRead
			if err := json.NewDecoder(request.Body).Decode(&pulse); err != nil || pulse.Reference != reference || pulse.Cursor != 0 {
				t.Fatalf("unexpected lease poll while input was pending: %+v, %v", pulse, err)
			}
			pulses++
			return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "running"}), nil
		}
		var input contract.TerminalInput
		if request.URL.Path != "/v1/terminal-input" || json.NewDecoder(request.Body).Decode(&input) != nil ||
			input.Reference != reference || input.Sequence != 1 || string(input.Data) != "once\n" {
			t.Fatalf("retry changed the original input: %+v", input)
		}
		calls++
		if calls == 1 {
			return nil, io.ErrUnexpectedEOF
		}
		return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "running", AckSequence: 1}), nil
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference, last: contract.TerminalView{Reference: reference, State: "running"},
	}
	input := []byte("once\n")
	if _, err := terminal.Input(t.Context(), input); !errors.Is(err, io.ErrUnexpectedEOF) || !terminal.AwaitingInput() {
		t.Fatalf("lost reply did not retain the pending operation: %v", err)
	}
	clear(input)
	if view, err := terminal.Poll(t.Context()); err != nil || view.AckSequence != 0 || !terminal.AwaitingInput() || calls != 1 || pulses != 1 {
		t.Fatalf("waiting input did not retain the shell through a read-only request payload: %+v, %v", view, err)
	}
	if _, err := terminal.Input(t.Context(), []byte("different\n")); err == nil {
		t.Fatal("another sequence was sent while the original was pending")
	}
	for range 2 {
		if view, err := terminal.RetryInput(t.Context()); err != nil || view.AckSequence != 1 || terminal.AwaitingInput() {
			t.Fatalf("failed to reconcile the original input: %+v, %v", view, err)
		}
	}
	if calls != 2 {
		t.Fatalf("acknowledged input was retried again: %d calls", calls)
	}
}

func TestMobileTerminalInputDistinguishesFirstChallengeFailureFromAmbiguousRetry(t *testing.T) {
	session, _, _ := mobileDesktopFixture(t, t.Context(), false)
	reference := mobileTerminalTestReference()
	transport := session.client.HTTP.Transport
	challenges, inputs := 0, 0
	session.client.HTTP.Transport = terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v1/machine-challenge":
			challenges++
			if challenges == 1 || challenges == 3 {
				return nil, context.DeadlineExceeded
			}
		case "/v1/terminal-input":
			inputs++
			var input contract.TerminalInput
			if err := json.NewDecoder(request.Body).Decode(&input); err != nil ||
				input.Reference != reference || input.Sequence != 1 || string(input.Data) != "second\n" {
				t.Fatalf("first real transmission did not reuse the unspent sequence: %+v, %v", input, err)
			}
			return nil, io.ErrUnexpectedEOF
		}
		return transport.RoundTrip(request)
	})
	terminal := &MobileTerminal{
		session: session, reference: reference,
		last: contract.TerminalView{Reference: reference, State: "running"},
	}

	if _, err := terminal.Input(t.Context(), []byte("first\n")); !IsTerminalInputNotSent(err) ||
		!errors.Is(err, context.DeadlineExceeded) || terminal.AwaitingInput() || len(terminal.pendingData) != 0 || inputs != 0 {
		t.Fatalf("failed initial challenge left input pending or attempted dispatch: %v", err)
	}
	if _, err := terminal.Input(t.Context(), []byte("second\n")); err == nil ||
		IsTerminalInputNotSent(err) || !terminal.AwaitingInput() || inputs != 1 {
		t.Fatalf("lost acknowledgement did not preserve ambiguous input: %v", err)
	}
	if _, err := terminal.RetryInput(t.Context()); !errors.Is(err, context.DeadlineExceeded) || IsTerminalInputNotSent(err) ||
		!terminal.AwaitingInput() || terminal.pending != 1 || string(terminal.pendingData) != "second\n" ||
		challenges != 3 || inputs != 1 {
		t.Fatalf("retry did not fail on the third challenge with original input still pending: %v (challenges %d, inputs %d)", err, challenges, inputs)
	}
}

func TestMobileTerminalDrainsUnknownOutputUntilBound(t *testing.T) {
	reference := mobileTerminalTestReference()
	calls := 0
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		if calls > 3 {
			t.Fatal("unknown drain sent another request after its deadline")
		}
		var requestView contract.TerminalRead
		if err := json.NewDecoder(request.Body).Decode(&requestView); err != nil || requestView.Reference != reference ||
			requestView.Cursor != uint64(calls-1) {
			t.Fatalf("drain changed the reference or cursor: %+v, %v", requestView, err)
		}
		if calls == 1 && request.URL.Path != "/v1/terminal-pulse" || calls > 1 && request.URL.Path != "/v1/terminal-read" {
			t.Fatalf("unknown drain used a lease-renewing or cleanup route: %s", request.URL.Path)
		}
		end := uint64(calls)
		if calls == 3 {
			end++
		}
		data := []byte("abc")
		return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "unknown", Reason: "cleanup-unverified",
			Cursor: uint64(calls), End: end, Data: data[calls-1 : calls]}), nil
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference, last: contract.TerminalView{Reference: reference, State: "running"},
	}
	view, err := terminal.Poll(t.Context())
	if err != nil || string(view.Data) != "a" || !terminal.Draining() || terminal.MoreOutput() || terminal.IncompleteOutput() {
		t.Fatalf("unknown status stopped at the cached end instead of entering drain: %+v, %v", view, err)
	}
	firstDeadline := terminal.drainUntil
	for _, expected := range []string{"b", "c"} {
		if view, err := terminal.Poll(t.Context()); err != nil || string(view.Data) != expected || !terminal.drainUntil.Equal(firstDeadline) {
			t.Fatalf("late output was lost or its deadline renewed: %+v, %v", view, err)
		}
	}
	if !terminal.MoreOutput() {
		t.Fatal("known unread output was not indicated while draining")
	}

	terminal.drainUntil = time.Now().Add(-time.Second)
	view, err = terminal.Poll(t.Context())
	if err != nil || calls != 3 || view.State != "unknown" || terminal.released ||
		terminal.Draining() || terminal.MoreOutput() || !terminal.IncompleteOutput() {
		t.Fatalf("expired drain released the terminal or failed to report incomplete output: %+v, %v", view, err)
	}
}

func TestMobileTerminalReadsLateOutputAfterLegacyClosedReport(t *testing.T) {
	reference := mobileTerminalTestReference()
	calls := 0
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1, 2:
			path := "/v1/terminal-pulse"
			if calls == 2 {
				path = "/v1/terminal-read"
			}
			var read contract.TerminalRead
			if request.URL.Path != path || json.NewDecoder(request.Body).Decode(&read) != nil || read.Reference != reference ||
				read.Cursor != uint64(calls-1) {
				t.Fatalf("unexpected drain request %s: %+v", request.URL.Path, read)
			}
			data := []byte("ab")
			return terminalFixtureResponse(t, contract.TerminalView{
				Reference: reference, State: "closed", Cursor: uint64(calls), End: uint64(calls), Data: data[calls-1 : calls],
			}), nil
		case 3:
			if request.URL.Path != "/v1/terminal-release" {
				t.Fatalf("explicit close did not release the terminal: %s", request.URL.Path)
			}
			return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "closed", End: 2}), nil
		default:
			t.Fatalf("unexpected extra request: %s", request.URL.Path)
			return nil, nil
		}
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference, last: contract.TerminalView{Reference: reference, State: "running"},
	}
	for _, expected := range []string{"a", "b"} {
		if view, err := terminal.Poll(t.Context()); err != nil || string(view.Data) != expected {
			t.Fatalf("lost terminal output after closure: %+v, %v", view, err)
		}
	}

	if !terminal.Draining() || terminal.IncompleteOutput() {
		t.Fatal("a legacy terminal still inside its drain window did not report ongoing drainage")
	}
	terminal.drainUntil = time.Now().Add(-time.Second)
	if _, err := terminal.Poll(t.Context()); err != nil || calls != 2 || terminal.Draining() || !terminal.IncompleteOutput() {
		t.Fatalf("legacy output polling did not stop after the bounded drain window: %v", err)
	}
	if _, err := terminal.Close(t.Context()); err != nil || !terminal.released || calls != 3 || !terminal.IncompleteOutput() {
		t.Fatalf("explicit disconnect did not preserve the expired output warning: %v", err)
	}
}

func TestMobileTerminalClosedDrainExpiresWithoutCursorProgress(t *testing.T) {
	reference := mobileTerminalTestReference()
	calls := 0
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		view := contract.TerminalView{Reference: reference, State: "closed", End: 3}
		switch calls {
		case 1:
			if request.URL.Path != "/v1/terminal-pulse" {
				t.Fatalf("first status used %s", request.URL.Path)
			}
			view.Cursor, view.Data = 1, []byte("a")
		case 2, 3, 4:
			var read contract.TerminalRead
			cursor := uint64(2)
			if calls == 2 {
				cursor = 1
			}
			if request.URL.Path != "/v1/terminal-read" || json.NewDecoder(request.Body).Decode(&read) != nil ||
				read.Reference != reference || read.Cursor != cursor {
				t.Fatalf("final drain changed route or cursor: %s %+v", request.URL.Path, read)
			}
			if calls == 3 {
				return nil, context.DeadlineExceeded
			}
			view.Cursor = 2
			if calls == 2 {
				view.Data = []byte("b")
			}
		case 5:
			if request.URL.Path != "/v1/terminal-release" {
				t.Fatalf("expired drain attempted another read or released automatically: %s", request.URL.Path)
			}
		default:
			t.Fatalf("unexpected final-output request: %s", request.URL.Path)
		}
		return terminalFixtureResponse(t, view), nil
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference, last: contract.TerminalView{Reference: reference, State: "running"},
	}
	if view, err := terminal.Poll(t.Context()); err != nil || view.Cursor != 1 ||
		!terminal.MoreOutput() || !terminal.Draining() {
		t.Fatalf("closed terminal did not enter its final drain: %+v, %v", view, err)
	}

	terminal.drainUntil = time.Now().Add(5 * time.Second)
	nearDeadline := terminal.drainUntil
	if view, err := terminal.Poll(t.Context()); err != nil || view.Cursor != 2 || !terminal.drainUntil.After(nearDeadline) {
		t.Fatalf("successful cursor progress did not extend the drain: %+v, %v", view, err)
	}
	extended := terminal.drainUntil
	if _, err := terminal.Poll(t.Context()); !errors.Is(err, context.DeadlineExceeded) || !terminal.drainUntil.Equal(extended) {
		t.Fatalf("a failed read extended the drain: %v", err)
	}
	if view, err := terminal.Poll(t.Context()); err != nil || view.Cursor != 2 || !terminal.drainUntil.Equal(extended) {
		t.Fatalf("a successful read without progress extended the drain: %+v, %v", view, err)
	}

	terminal.drainUntil = time.Now().Add(-time.Second)
	view, err := terminal.Poll(t.Context())
	if err != nil || calls != 4 || view.State != "closed" || view.Cursor != 2 || view.End != 3 || terminal.released ||
		terminal.Draining() || terminal.MoreOutput() || !terminal.IncompleteOutput() {
		t.Fatalf("stalled final output did not stop while retaining the terminal: %+v, %v", view, err)
	}
	if _, err := terminal.Close(t.Context()); err != nil || calls != 5 || !terminal.released || !terminal.IncompleteOutput() {
		t.Fatalf("explicit release lost the incomplete-output result: %v", err)
	}
}

func mobileTerminalTestReference() contract.TerminalReference {
	return contract.TerminalReference{
		Schema: contract.TerminalVersion, ID: remote.Hash("terminal"), Epoch: remote.Hash("epoch"),
		Target: contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation")},
	}
}

func TestMobileTerminalRejectsStaleCatalogWithoutRetainingSlot(t *testing.T) {
	ctx := t.Context()
	session, _, catalog := mobileDesktopFixture(t, ctx, false)
	transport := session.client.HTTP.Transport
	var closeCalls int
	session.client.HTTP.Transport = terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/terminal-close" || request.URL.Path == "/v1/terminal-release" {
			closeCalls++
		}
		return transport.RoundTrip(request)
	})

	terminal, _, err := session.OpenMobileTerminal(ctx, catalog.Target, remote.Hash("old epoch"), "work", 80, 24)
	if !errors.Is(err, remote.ErrTerminalEpochChanged) || terminal != nil || closeCalls != 0 {
		t.Fatalf("stale catalog retained an unopened terminal or attempted cleanup: %v (cleanup requests: %d)", err, closeCalls)
	}
}

func TestMobileTerminalUnconfirmedOpenPreservesDetachedCleanupWarning(t *testing.T) {
	ctx := t.Context()
	session, _, catalog := mobileDesktopFixture(t, ctx, false)
	transport := session.client.HTTP.Transport
	var paths []string
	var original contract.TerminalReference
	session.client.HTTP.Transport = terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v1/terminal-open":
			paths = append(paths, request.URL.Path)
			var intent contract.TerminalOpen
			if err := json.NewDecoder(request.Body).Decode(&intent); err != nil {
				t.Fatal(err)
			}
			original = intent.Reference()
			return nil, io.ErrUnexpectedEOF
		case "/v1/terminal-close":
			paths = append(paths, request.URL.Path)
			copy, err := request.GetBody()
			if err != nil {
				t.Fatal(err)
			}
			defer copy.Close()
			var closed contract.TerminalReference
			if err := json.NewDecoder(copy).Decode(&closed); err != nil || closed != original {
				t.Fatalf("cleanup changed the exact old reference: %+v, %v", closed, err)
			}
		}
		return transport.RoundTrip(request)
	})

	terminal, view, err := session.OpenMobileTerminal(ctx, catalog.Target, remote.Hash("old epoch"), "work", 80, 24)
	if !errors.Is(err, io.ErrUnexpectedEOF) || terminal != nil ||
		view.State != "unknown" || view.Reason != "broker-epoch-changed" {
		t.Fatalf("lost open discarded its authenticated local detachment warning: handle %v, %+v, %v", terminal != nil, view, err)
	}
	if len(paths) != 2 || paths[0] != "/v1/terminal-open" || paths[1] != "/v1/terminal-close" {
		t.Fatalf("unexpected open reconciliation routes: %v", paths)
	}
}

func TestMobileTerminalRetainsUnconfirmedOpenForCleanup(t *testing.T) {
	target := contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation")}
	var original contract.TerminalOpen
	brokerCanConfirmExpiry := false
	var closeCalls, releaseCalls int
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v1/terminal-open":
			var open contract.TerminalOpen
			if err := json.NewDecoder(request.Body).Decode(&open); err != nil || original.ID != "" {
				t.Fatalf("unexpected terminal open: %v", err)
			}
			original = open
		case "/v1/terminal-close":
			var reference contract.TerminalReference
			if err := json.NewDecoder(request.Body).Decode(&reference); err != nil || reference != original.Reference() {
				t.Fatalf("close changed terminal identity: %+v, %v", reference, err)
			}
			closeCalls++
		case "/v1/terminal-release":
			payload, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatal(err)
			}
			var open contract.TerminalOpen
			if err := remote.Decode(payload, &open); err != nil || open.ID != original.ID ||
				open.Validate() != nil || !open.Deadline.Equal(original.Deadline) {
				t.Fatalf("release did not prove the exact open: %+v, %v", open, err)
			}
			releaseCalls++
			if !brokerCanConfirmExpiry {
				var legacyReference contract.TerminalReference
				if remote.Decode(payload, &legacyReference) == nil {
					t.Fatal("a legacy broker could accept this as a reference-only release")
				}
				return &http.Response{StatusCode: http.StatusConflict, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
			return terminalFixtureResponse(t, contract.TerminalView{Reference: original.Reference(), State: "closed"}), nil
		default:
			t.Fatalf("cleanup-only handle sent data to route %s", request.URL.Path)
		}
		return nil, io.ErrUnexpectedEOF
	})
	session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
	terminal, _, err := session.OpenMobileTerminal(t.Context(), target, remote.Hash("epoch"), "work", 80, 24)
	if err == nil || terminal == nil || !terminal.CleanupOnly() || closeCalls != 1 || releaseCalls != 1 {
		t.Fatalf("lost open and close replies did not preserve the pending reference: %v", err)
	}
	if _, err := terminal.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := terminal.Input(t.Context(), []byte("blocked\n")); err == nil {
		t.Fatal("cleanup-only handle accepted input")
	}
	if _, err := terminal.Close(t.Context()); err == nil || closeCalls != 2 || releaseCalls != 2 {
		t.Fatal("an absent release could clear the handle while the open was still admissible")
	}

	brokerCanConfirmExpiry = true
	if view, err := terminal.Close(t.Context()); err != nil || view.State != "closed" || closeCalls != 3 || releaseCalls != 3 {
		t.Fatalf("expired original open did not reconcile its release: %+v, %v", view, err)
	}
}

func TestMobileTerminalDetachesObsoleteHandleWithoutConfirmingCleanup(t *testing.T) {
	for _, initialState := range []string{"running", "closed"} {
		t.Run(initialState, func(t *testing.T) {
			session, _, catalog := mobileDesktopFixture(t, t.Context(), false)
			reference := mobileTerminalTestReference()
			reference.Target = catalog.Target
			transport := session.client.HTTP.Transport
			var requests []string
			session.client.HTTP.Transport = terminalTestTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.Path == "/v1/terminal-close" || request.URL.Path == "/v1/terminal-release" {
					requests = append(requests, request.URL.Path)
					body, err := request.GetBody()
					if err != nil {
						t.Fatal(err)
					}
					defer body.Close()

					var sent contract.TerminalReference
					if err := json.NewDecoder(body).Decode(&sent); err != nil || sent != reference {
						t.Fatalf("cleanup changed the original reference: %+v, %v", sent, err)
					}
				}
				return transport.RoundTrip(request)
			})
			terminal := &MobileTerminal{
				session: session, reference: reference,
				last: contract.TerminalView{Reference: reference, State: initialState},
			}
			for range 2 {
				view, err := terminal.Close(t.Context())
				if err != nil || !terminal.released || view.Reference != reference ||
					view.State != "unknown" || view.Reason != "broker-epoch-changed" {
					t.Fatalf("the old handle was retained or native cleanup was incorrectly confirmed: %+v, %v", view, err)
				}
			}

			want := "/v1/terminal-close"
			if initialState == "closed" {
				want = "/v1/terminal-release"
			}
			if len(requests) != 1 || requests[0] != want {
				t.Fatalf("detaching the old handle made unexpected requests: %v", requests)
			}
		})
	}
}

func TestMobileTerminalDoesNotTrustUnverifiedOrLegacyEpochConflict(t *testing.T) {
	for _, body := range []string{"remote operation rejected", remote.ErrTerminalReferenceObsolete.Error()} {
		reference := mobileTerminalTestReference()
		transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusConflict, Body: io.NopCloser(bytes.NewBufferString(body))}, nil
		})
		terminal := &MobileTerminal{
			session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
			reference: reference,
			last:      contract.TerminalView{Reference: reference, State: "running"},
		}

		view, err := terminal.Close(t.Context())
		if err == nil || terminal.released || view.Reason == "broker-epoch-changed" {
			t.Fatalf("unverified conflict discarded a live handle: %+v, %v", view, err)
		}
	}
}

func TestMobileTerminalKeepsUnverifiedCleanupForAnOpenedShell(t *testing.T) {
	reference := mobileTerminalTestReference()
	var paths []string
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		view := contract.TerminalView{Reference: reference, State: "unknown", Reason: "cleanup-unverified", End: 1}
		switch request.URL.Path {
		case "/v1/terminal-pulse":
			view.Cursor, view.Data = 1, []byte("x")
		case "/v1/terminal-close":
			var requested contract.TerminalReference
			if err := json.NewDecoder(request.Body).Decode(&requested); err != nil || requested != reference {
				t.Fatalf("disconnect changed the terminal reference: %+v, %v", requested, err)
			}
		default:
			t.Fatalf("unverified cleanup sent an unexpected request: %s", request.URL.Path)
		}
		return terminalFixtureResponse(t, view), nil
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference,
		last:      contract.TerminalView{Reference: reference, State: "running"},
	}

	if view, err := terminal.Poll(t.Context()); err != nil || view.State != "unknown" || string(view.Data) != "x" {
		t.Fatalf("terminal did not expose unverified cleanup and retained output: %+v, %v", view, err)
	}
	for attempts := 1; attempts <= 2; attempts++ {
		view, err := terminal.Close(t.Context())
		if err == nil || view.State != "unknown" || terminal.released || len(paths) != attempts+1 {
			t.Fatalf("attempt %d lost follow-up cleanup: %+v, %v, %v", attempts, view, err, paths)
		}
	}
}

func TestMobileTerminalRetriesCleanupAfterUnknownReport(t *testing.T) {
	reference := mobileTerminalTestReference()
	var paths []string
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		var requested contract.TerminalReference
		if err := json.NewDecoder(request.Body).Decode(&requested); err != nil || requested != reference {
			t.Fatalf("cleanup retry changed the reference: %+v, %v", requested, err)
		}
		paths = append(paths, request.URL.Path)
		return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "closed"}), nil
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference, cleanupOnly: true,
		last: contract.TerminalView{Reference: reference, State: "unknown"},
	}
	if view, err := terminal.Close(t.Context()); err != nil || view.State != "closed" || !terminal.released {
		t.Fatalf("retry did not verify recovery of the previously unknown terminal: %+v, %v", view, err)
	}
	if len(paths) != 2 || paths[0] != "/v1/terminal-close" || paths[1] != "/v1/terminal-release" {
		t.Fatalf("unexpected cleanup sequence: %v", paths)
	}
}

func TestMobileTerminalWaitsForSameEpochRetirementAfterGrantRevoked(t *testing.T) {
	reference := mobileTerminalTestReference()
	retired := false
	var paths []string
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		switch request.URL.Path {
		case "/v1/terminal-read":
			return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(bytes.NewBufferString("access denied"))}, nil
		case "/v1/terminal-close", "/v1/terminal-release":
			var requested contract.TerminalReference
			if err := json.NewDecoder(request.Body).Decode(&requested); err != nil || requested != reference {
				t.Fatalf("cleanup changed the reference: %+v, %v", requested, err)
			}
			if retired {
				return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "closed"}), nil
			}
			if request.URL.Path == "/v1/terminal-close" {
				return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "running"}), nil
			}
		}

		t.Fatalf("unexpected terminal request: %s", request.URL.Path)
		return nil, nil
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference,
		last:      contract.TerminalView{Reference: reference, State: "running"},
	}

	if _, err := terminal.Close(t.Context()); err == nil || terminal.released {
		t.Fatalf("read denial confirmed retirement: released=%t, err=%v", terminal.released, err)
	}
	if len(paths) != 2 || paths[0] != "/v1/terminal-close" || paths[1] != "/v1/terminal-read" {
		t.Fatalf("expected close followed by the denied read, got %v", paths)
	}

	retired = true
	if view, err := terminal.Close(t.Context()); err != nil || view.State != "closed" || !terminal.released {
		t.Fatalf("verified retirement did not release the local terminal: %+v, %v", view, err)
	}
}

func TestMobileTerminalVerifiedCleanupDoesNotCertifyFinalOutput(t *testing.T) {
	reference := mobileTerminalTestReference()
	var paths []string
	transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		var sent contract.TerminalReference
		if err := remote.Decode(body, &sent); err != nil || sent != reference {
			t.Fatalf("cleanup did not use the exact original reference: %+v, %v", sent, err)
		}
		paths = append(paths, request.URL.Path)
		return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "closed", End: 1}), nil
	})
	terminal := &MobileTerminal{
		session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
		reference: reference,
		last:      contract.TerminalView{Reference: reference, State: "running"},
	}
	if err := terminal.recordStatus(contract.TerminalView{Reference: reference, State: "unknown", End: 2}); err != nil {
		t.Fatal(err)
	}
	terminal.cursor = 2
	view, err := terminal.Close(t.Context())
	if err != nil || view.State != "closed" || !terminal.released || !terminal.IncompleteOutput() {
		t.Fatalf("verified cleanup was lost or also certified the final output: %+v, %v", view, err)
	}
	if len(paths) != 2 || paths[0] != "/v1/terminal-close" || paths[1] != "/v1/terminal-release" {
		t.Fatalf("counter mismatch bypassed the broker release: %v", paths)
	}
}

func TestMobileTerminalClosedViewKeepsUnacknowledgedInputUnconfirmed(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		releaseAck uint64
	}{
		{name: "still unconfirmed", releaseAck: 1},
		{name: "acknowledged by release", releaseAck: 2},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			reference := mobileTerminalTestReference()
			var paths []string
			transport := terminalTestTransport(func(request *http.Request) (*http.Response, error) {
				paths = append(paths, request.URL.Path)
				view := contract.TerminalView{Reference: reference, State: "closed", Reason: "exited", AckSequence: 1}
				switch request.URL.Path {
				case "/v1/terminal-pulse":
				case "/v1/terminal-release":
					view.AckSequence = scenario.releaseAck
				default:
					t.Fatalf("closed terminal tried an unexpected action: %s", request.URL.Path)
				}
				return terminalFixtureResponse(t, view), nil
			})
			terminal := &MobileTerminal{
				session:   &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}},
				reference: reference, pending: 2, pendingData: []byte("previous input\n"),
				last: contract.TerminalView{Reference: reference, State: "running", AckSequence: 1},
			}

			view, err := terminal.Poll(t.Context())
			if err != nil || view.State != "closed" || view.Reason != "input-uncertain" ||
				!terminal.AwaitingInput() || len(terminal.pendingData) != 0 {
				t.Fatalf("closed view lost the unacknowledged input state: %+v, %v", view, err)
			}
			if _, err := terminal.RetryInput(t.Context()); err == nil || len(paths) != 1 {
				t.Fatalf("closed terminal allowed a retry: %v, %v", paths, err)
			}
			view, err = terminal.Close(t.Context())
			uncertain := scenario.releaseAck == 1
			if err != nil || !terminal.released || len(paths) != 2 || paths[1] != "/v1/terminal-release" ||
				(view.Reason == "input-uncertain") != uncertain || terminal.AwaitingInput() != uncertain ||
				view.AckSequence != scenario.releaseAck {
				t.Fatalf("release changed input confirmation without evidence: %+v, %v, paths %v", view, err, paths)
			}
		})
	}
}

func TestMobileTerminalCanConfirmInputAfterUnknownView(t *testing.T) {
	reference := mobileTerminalTestReference()
	terminal := &MobileTerminal{
		session: &Session{}, reference: reference, pending: 2, pendingData: []byte("previous input\n"),
		last: contract.TerminalView{Reference: reference, State: "running", AckSequence: 1},
	}
	if err := terminal.recordStatus(contract.TerminalView{Reference: reference, State: "unknown", AckSequence: 1,
		Reason: "cleanup-unverified"}); err != nil || !terminal.AwaitingInput() || len(terminal.pendingData) != 0 {
		t.Fatalf("unknown cleanup forgot the sequence or retained retryable bytes: %v", err)
	}
	if err := terminal.recordCloseStatus(contract.TerminalView{Reference: reference, State: "closed", AckSequence: 3,
		Reason: "closed"}); err != nil || !terminal.AwaitingInput() || terminal.last.AckSequence != 1 ||
		terminal.last.Reason != "input-uncertain" {
		t.Fatalf("inconsistent close counters settled the wrong input: %+v, %v", terminal.last, err)
	}
	if _, err := terminal.RetryInput(t.Context()); err == nil {
		t.Fatal("inconsistent close counters made an input retryable")
	}
	if err := terminal.recordStatus(contract.TerminalView{Reference: reference, State: "closed", AckSequence: 2,
		Reason: "closed"}); err != nil || terminal.AwaitingInput() || terminal.last.Reason != "closed" {
		t.Fatalf("exact later acknowledgement did not settle the input: %+v, %v", terminal.last, err)
	}
}
