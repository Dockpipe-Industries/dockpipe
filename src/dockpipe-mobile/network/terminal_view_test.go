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
			return terminalFixtureResponse(t, contract.TerminalView{Reference: reference, State: "closed"}), nil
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
	if _, err := terminal.Close(t.Context()); err != nil || !terminal.released || calls != 3 {
		t.Fatalf("explicit disconnect did not release the drained terminal: %v", err)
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
