//go:build linux && (amd64 || arm64)

package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/lib/domain/browser"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/browserrender"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTPairedBrowserLifecycle(t *testing.T) {
	testRESTBrowserLifecycle(t, true)
}

func TestRESTEmbeddedBrowserLifecycle(t *testing.T) {
	testRESTBrowserLifecycle(t, false)
}

func testRESTBrowserLifecycle(t *testing.T, paired bool) {
	t.Helper()
	chromium := os.Getenv("DOCKPIPE_TEST_CHROMIUM")
	if chromium == "" {
		t.Skip("set DOCKPIPE_TEST_CHROMIUM to an installed Chromium executable")
	}
	const callerToken = "fixture-caller-token-000000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-operator-token-000000000000000")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	submitted := make(chan string, 1)
	slowLoadStarted := make(chan string, 2)
	slowLoadCancelled := make(chan string, 2)
	var navigationRequests atomic.Int32
	var printImage bytes.Buffer
	pixels := image.NewRGBA(image.Rect(0, 0, 128, 128))
	random := rand.New(rand.NewPCG(18, 23))
	for index := 0; index < len(pixels.Pix); index += 4 {
		pixels.Pix[index] = byte(random.Uint32())
		pixels.Pix[index+1] = byte(random.Uint32())
		pixels.Pix[index+2] = byte(random.Uint32())
		pixels.Pix[index+3] = 255
	}
	if err := png.Encode(&printImage, pixels); err != nil {
		t.Fatal(err)
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/print-image.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(printImage.Bytes())
			return
		}
		if r.URL.Path == "/slow-browser-script" {
			phase := r.URL.Query().Get("phase")
			select {
			case slowLoadStarted <- phase:
			case <-ctx.Done():
				return
			}
			select {
			case <-r.Context().Done():
				select {
				case slowLoadCancelled <- phase:
				case <-ctx.Done():
				}
			case <-ctx.Done():
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/slow-browser-page" {
			phase := r.URL.Query().Get("phase")
			if phase != "rest" && phase != "sdk" {
				http.Error(w, "invalid fixture phase", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprintf(w, `<!doctype html><title>Slow fixture</title><script src="/slow-browser-script?phase=%s"></script>`, phase)
			return
		}
		if r.URL.Path == "/semantic-fixture" {
			_, _ = io.WriteString(w, "<!doctype html>")
			for index := 0; index < browser.MaxSemanticNodes+4; index++ {
				_, _ = fmt.Fprintf(w, "<button>Fixture control %d</button>", index)
			}
			_, _ = io.WriteString(w, `<button onclick="this.textContent = 'Late action complete'">Late action target</button>
				<button>Late action other</button>`)
			return
		}
		if r.URL.Path == "/print-fixture" {
			_, _ = io.WriteString(w, `<img src="/print-image.png" onload="this.insertAdjacentHTML('afterend','<button>Print ready</button>')">`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/history-fixture" {
			_, _ = io.WriteString(w, `<script>
				for (let index = 1; index <= 22; index++) history.pushState({}, "", "#"+index);
			</script><button>History ready</button>`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/navigation" {
			w.Header().Set("Cache-Control", "no-store")
			_, _ = fmt.Fprintf(w, "<button>Navigation ready</button><button>Navigation request %d</button>", navigationRequests.Add(1))
			return
		}
		if r.Method == http.MethodPost {
			select {
			case submitted <- r.FormValue("note"):
			default:
			}
			_, _ = io.WriteString(w, "<p>Saved</p>")
			return
		}
		_, _ = io.WriteString(w, `<!doctype html><script>window.find = () => true</script><form method="post">
			<label for="note">Note</label><input id="note" name="note">
			<button type="submit">Save note</button></form>`)
	}))
	t.Cleanup(origin.Close)

	originAddress := strings.TrimPrefix(origin.URL, "http://")
	config := workflowCapabilityConfig{Enable: []string{"browser"}}
	var renderer string
	if paired {
		config.ScopedState, renderer = startPairedBrowserFixture(t, ctx, chromium, originAddress)
	} else {
		config.Enable = append(config.Enable, "terminal")
		config.LocalTerminal = &remote.TerminalProfile{Executable: "/bin/sh", Args: []string{"-i"}}
		config.LocalBrowser = &localBrowserConfig{Chromium: chromium, Destination: originAddress}
		config.ScopedState = t.TempDir()
	}
	workspace := t.TempDir()
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capabilities, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	sdk := api.NewClient(endpoint, callerToken, nil)
	rest := api.NewClient(endpoint, callerToken, nil)

	var catalogs []contract.NetworkCatalog
	for len(catalogs) == 0 {
		catalogs, err = sdk.BrowserCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) == 0 {
			select {
			case <-ctx.Done():
				t.Fatal("the renderer did not publish its catalog")
			case <-time.After(40 * time.Millisecond):
			}
		}
	}
	if len(catalogs) != 1 || !contract.ValidBrowserRenderer(catalogs[0].BrowserRenderer) ||
		(renderer != "" && catalogs[0].BrowserRenderer != renderer) {
		t.Fatalf("unexpected renderer catalog: %+v", catalogs)
	}

	if !paired {
		fromLocal, err := sdk.BrowserCatalogFrom(ctx, api.CatalogRequest{Source: "local"})
		if err != nil || !slices.EqualFunc(fromLocal, catalogs, func(left, right contract.NetworkCatalog) bool {
			return left.Target == right.Target && left.BrowserRenderer == right.BrowserRenderer
		}) {
			t.Fatalf("local renderer was unavailable without paired state: %+v, %v", fromLocal, err)
		}
		if _, err := sdk.BrowserCatalogFrom(ctx, api.CatalogRequest{Source: "paired"}); err == nil {
			t.Fatal("explicit paired catalog concealed a pairing error")
		}
	}

	target := catalogs[0].Target
	empty, err := sdk.ListBrowserSessions(ctx)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("new service should have no active browser sessions: %+v, %v", empty, err)
	}
	stale := target
	stale.Generation = remote.Hash("stale browser generation")
	_, err = sdk.OpenBrowser(ctx, stale)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	session, err := sdk.OpenBrowser(ctx, target)
	if err != nil || session.ID == "" {
		t.Fatalf("open browser: %+v, %v", session, err)
	}

	view := callRESTBrowserAction(t, ctx, rest, session.ID, browser.Command{Kind: "navigate", Address: origin.URL})
	if !view.Ready {
		t.Fatalf("navigate to worker fixture: %s", view.Message)
	}
	waitRESTBrowserElement(t, ctx, rest, session.ID, "button", "Save note")
	find := callRESTBrowserAction(t, ctx, rest, session.ID, browser.Command{
		Kind: "find", Find: &browser.FindOptions{Text: "Save note"},
	})
	if !find.Ready || find.Find == nil || !find.Find.Matched || len(find.Image) != 0 {
		t.Fatalf("REST did not find literal active-tab text: %+v", find)
	}
	second := api.NewClient(endpoint, callerToken, nil)
	reconnected := api.NewClient(endpoint, callerToken, nil)
	operator := api.NewClient(endpoint, "fixture-operator-token-000000000000000", nil)
	_, err = operator.ListBrowserSessions(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)
	existing, err := reconnected.ListBrowserSessions(ctx)
	if err != nil || len(existing) != 1 || existing[0].BrowserReference != session ||
		existing[0].Target != target || !existing[0].ExpiresAt.After(time.Now()) {
		t.Fatalf("a new client could not discover the exact live browser: %+v, %v", existing, err)
	}
	independent := callWorkflowCapability[api.BrowserReference](t, ctx, second, "dockpipe.browser.open", target)
	if independent.ID == "" || independent.ID == session.ID {
		t.Fatalf("working browser sessions share a reference: %+v", independent)
	}
	_, err = reconnected.OpenBrowser(ctx, target)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	listed, err := reconnected.ListBrowserSessions(ctx)
	fromCapability := callWorkflowCapability[[]api.BrowserSession](t, ctx, second, "dockpipe.browser.sessions", struct{}{})
	if err != nil || len(listed) != 2 || !slices.Equal(listed, fromCapability) ||
		!slices.ContainsFunc(listed, func(item api.BrowserSession) bool {
			return item.BrowserReference == independent && item.Target == target
		}) {
		t.Fatalf("raw and typed REST did not report both browser sessions: %+v / %+v, %v", fromCapability, listed, err)
	}
	independentHistory, err := reconnected.BrowserHistory(ctx, independent)
	if err != nil || len(independentHistory.Entries) != 0 {
		t.Fatalf("a fresh session inherited another session's navigation: %+v, %v", independentHistory, err)
	}
	independentTabs, err := reconnected.OpenBrowserTab(ctx, independent)
	if err != nil || len(independentTabs.Tabs) != 2 {
		t.Fatalf("open a second tab in the fresh browser: %+v, %v", independentTabs, err)
	}
	originalTabs, err := reconnected.ListBrowserTabs(ctx, session)
	if err != nil || len(originalTabs.Tabs) != 1 {
		t.Fatalf("changing the fresh browser's tabs affected the original: %+v, %v", originalTabs, err)
	}
	if _, err := reconnected.CloseBrowser(ctx, independent); err != nil {
		t.Fatal(err)
	}
	remaining, err := reconnected.ListBrowserSessions(ctx)
	if err != nil || len(remaining) != 1 || remaining[0] != existing[0] {
		t.Fatalf("closing one browser affected the other: %+v, %v", remaining, err)
	}

	match, err := sdk.FindBrowserText(ctx, session, browser.FindOptions{Text: "Save note", Backwards: true, CaseSensitive: true})
	if err != nil || !match.Matched {
		t.Fatalf("REST SDK could not search the existing browser after reconnect: %+v, %v", match, err)
	}
	for _, text := range []string{"save NOTE", `a"\b search that is absent`} {
		match, err := sdk.FindBrowserText(ctx, session, browser.FindOptions{Text: text, CaseSensitive: true})
		if err != nil || match.Matched {
			t.Fatalf("isolated browser returned a match for %q: %+v, %v", text, match, err)
		}
	}

	capture, err := sdk.BrowserAction(ctx, api.BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "capture"}})
	if err != nil || !capture.Ready || len(capture.Image) == 0 {
		t.Fatalf("capture through the REST SDK: ready=%t, bytes=%d, error=%v", capture.Ready, len(capture.Image), err)
	}
	export := callRESTBrowserAction(t, ctx, second, session.ID, browser.Command{Kind: "capture-export"})
	if !export.Ready || export.Screenshot == nil || len(export.Image) != 0 {
		t.Fatalf("REST did not return a bounded screenshot manifest: %+v", export)
	}
	download, err := sdk.DownloadBrowserScreenshot(ctx, session, *export.Screenshot)
	if err != nil || !bytes.Equal(download, capture.Image) {
		t.Fatalf("REST SDK did not reconstruct the same PNG: bytes=%d, error=%v", len(download), err)
	}
	_, err = sdk.ReadBrowserScreenshot(ctx, session, browser.ScreenshotRead{SHA256: export.Screenshot.SHA256, Offset: export.Screenshot.Size})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	testRESTBrowserTabs(t, ctx, sdk, second, session, origin.URL)
	testRESTBrowserNavigation(t, ctx, sdk, second, session, origin.URL, &navigationRequests)
	testRESTBrowserStopLoading(t, ctx, sdk, second, session, origin.URL, slowLoadStarted, slowLoadCancelled)
	testRESTBrowserHistoryPages(t, ctx, sdk, second, session, origin.URL)
	testRESTBrowserViewport(t, ctx, sdk, second, session)
	testRESTBrowserPrint(t, ctx, sdk, second, session, origin.URL)
	testRESTBrowserSnapshotFilter(t, ctx, sdk, second, session, origin.URL)
	snapshotID, note := waitRESTBrowserElement(t, ctx, second, session.ID, "textbox", "Note")
	view = callRESTBrowserAction(t, ctx, second, session.ID, browser.Command{
		Kind: "element-type", SnapshotID: snapshotID, ElementRef: note, Text: "Dockpipe browser fixture",
	})
	if !view.Ready {
		t.Fatalf("type through REST: %s", view.Message)
	}
	snapshotID, save := waitRESTBrowserElement(t, ctx, second, session.ID, "button", "Save note")
	view = callRESTBrowserAction(t, ctx, second, session.ID, browser.Command{
		Kind: "element-click", SnapshotID: snapshotID, ElementRef: save,
	})
	if !view.Ready {
		t.Fatalf("click through REST: %s", view.Message)
	}
	select {
	case note := <-submitted:
		if note != "Dockpipe browser fixture" {
			t.Fatalf("unexpected submitted note: %q", note)
		}
	case <-ctx.Done():
		t.Fatal("the fixture did not receive the form submission")
	}
	closed, err := sdk.CloseBrowser(ctx, session)
	if err != nil || closed != session {
		t.Fatalf("close browser: %+v, %v", closed, err)
	}
	_, err = sdk.BrowserAction(ctx, api.BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "capture"}})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
}

func testRESTBrowserStopLoading(t *testing.T, ctx context.Context, sdk *api.Client, client *api.Client, session api.BrowserReference, origin string, started, cancelled <-chan string) {
	t.Helper()
	_, err := sdk.NavigateBrowser(ctx, session, "file:///fixture.txt")
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	tab, err := sdk.OpenBrowserTab(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	awaitPhase := func(events <-chan string, phase, operation string) {
		t.Helper()
		timer := time.NewTimer(4 * time.Second)
		defer timer.Stop()
		select {
		case actual := <-events:
			if actual != phase {
				t.Fatalf("%s the wrong fixture request: got %q, want %q", operation, actual, phase)
			}
		case <-timer.C:
			t.Fatalf("the browser did not %s the %s fixture request", operation, phase)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	for _, phase := range []string{"rest", "sdk"} {
		address := origin + "/slow-browser-page?phase=" + phase
		if phase == "rest" {
			command := browser.Command{Kind: "navigation-go", Address: address}
			view := callRESTBrowserAction(t, ctx, client, session.ID, command)
			if !view.Ready || view.NavigationStart == nil || view.NavigationStart.RequestedAddress != address || len(view.Image) != 0 {
				t.Fatalf("start slow browser fixture without taking a screenshot: %+v", view)
			}
		} else {
			start, err := sdk.NavigateBrowser(ctx, session, address)
			if err != nil || start.RequestedAddress != address {
				t.Fatalf("REST SDK did not accept the requested address: %+v, %v", start, err)
			}
		}
		awaitPhase(started, phase, "start")

		var state browser.NavigationState
		if phase == "rest" {
			view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigation-stop"})
			if !view.Ready || view.Navigation == nil || len(view.Image) != 0 {
				t.Fatalf("REST stop did not return navigation state without an image: %+v", view)
			}
			state = *view.Navigation
		} else {
			state, err = sdk.StopBrowserLoading(ctx, session)
			if err != nil {
				t.Fatal(err)
			}
		}
		awaitPhase(cancelled, phase, "cancel")
		if state.Address != address {
			t.Fatalf("stopping the load changed the committed address: %+v", state)
		}
	}

	remaining, err := sdk.CloseBrowserTab(ctx, session, tab.ActiveTabID)
	if err != nil || len(remaining.Tabs) != 1 {
		t.Fatalf("stop loading changed the session's tab lifecycle: %+v, %v", remaining, err)
	}
}

func testRESTBrowserSnapshotFilter(t *testing.T, ctx context.Context, sdk *api.Client, client *api.Client, session api.BrowserReference, origin string) {
	t.Helper()
	tab, err := sdk.OpenBrowserTab(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	navigate := browser.Command{Kind: "navigate", Address: origin + "/semantic-fixture"}
	if view := callRESTBrowserAction(t, ctx, client, session.ID, navigate); !view.Ready {
		t.Fatalf("open semantic fixture: %s", view.Message)
	}

	for {
		first, err := sdk.BrowserSnapshot(ctx, session, nil)
		if err != nil {
			t.Fatal(err)
		}
		if first.Truncated {
			if len(first.Elements) != browser.MaxSemanticNodes {
				t.Fatalf("unexpected size for the unfiltered snapshot: %d", len(first.Elements))
			}
			for _, element := range first.Elements {
				if strings.Contains(element.Name, "Late action") {
					t.Fatal("the late control was already visible in the unfiltered snapshot")
				}
			}
			break
		}
		waitForRESTFixture(t, ctx)
	}

	filter := browser.SnapshotFilter{Role: "BUTTON", NameContains: "LATE action", Limit: 1}
	view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "snapshot-controls", SnapshotFilter: &filter})
	if !view.Ready || view.Snapshot == nil || !view.Snapshot.Truncated || len(view.Snapshot.Elements) != 1 {
		t.Fatalf("REST did not apply the role, name and result limit: %+v", view)
	}
	element := view.Snapshot.Elements[0]
	if element.Name != "Late action target" || element.Role != "button" || element.Ref == 0 {
		t.Fatalf("REST did not find the actionable control beyond the normal response limit: %+v", element)
	}

	invalid := browser.SnapshotFilter{Limit: browser.MaxFilteredSemanticNodes + 1}
	_, err = sdk.BrowserSnapshot(ctx, session, &invalid)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	snapshot, err := sdk.BrowserSnapshot(ctx, session, &filter)
	if err != nil || !snapshot.Truncated || snapshot.ID == view.Snapshot.ID || !slices.Equal(snapshot.Elements, view.Snapshot.Elements) {
		t.Fatalf("REST SDK filter did not match REST capability: %+v, %v", snapshot, err)
	}
	stale := browser.Command{Kind: "element-click", SnapshotID: view.Snapshot.ID, ElementRef: element.Ref}
	if result := callRESTBrowserAction(t, ctx, client, session.ID, stale); result.Ready {
		t.Fatal("a filtered snapshot reference stayed valid after a refresh")
	}
	click := browser.Command{Kind: "element-click", SnapshotID: snapshot.ID, ElementRef: element.Ref}
	if result := callRESTBrowserAction(t, ctx, client, session.ID, click); !result.Ready {
		t.Fatalf("click the control from the REST snapshot through REST capability: %s", result.Message)
	}
	completed, err := sdk.BrowserSnapshot(ctx, session, &browser.SnapshotFilter{Role: "button", NameContains: "Late action complete"})
	if err != nil || len(completed.Elements) != 1 || completed.Truncated {
		t.Fatalf("filtered control did not activate: %+v, %v", completed, err)
	}
	if _, err := sdk.CloseBrowserTab(ctx, session, tab.ActiveTabID); err != nil {
		t.Fatal(err)
	}
}

func testRESTBrowserTabs(t *testing.T, ctx context.Context, sdk *api.Client, client *api.Client, session api.BrowserReference, origin string) {
	t.Helper()
	initial, err := sdk.ListBrowserTabs(ctx, session)
	if err != nil || len(initial.Tabs) != 1 || initial.Tabs[0].ID != initial.ActiveTabID {
		t.Fatalf("browser started with an unexpected tab set: %+v, %v", initial, err)
	}
	staleID, staleRef := waitRESTBrowserElement(t, ctx, client, session.ID, "textbox", "Note")
	opened, err := sdk.OpenBrowserTab(ctx, session)
	if err != nil || len(opened.Tabs) != 2 || opened.ActiveTabID == initial.ActiveTabID {
		t.Fatalf("could not open a second isolated browser tab: %+v, %v", opened, err)
	}
	other := opened.ActiveTabID
	view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigate", Address: origin + "/second"})
	if !view.Ready {
		t.Fatalf("could not navigate the second tab: %+v", view)
	}
	freshID, _ := waitRESTBrowserElement(t, ctx, client, session.ID, "textbox", "Note")
	if freshID <= staleID {
		t.Fatal("the second tab reused an old snapshot ID")
	}
	stale := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{
		Kind: "element-type", SnapshotID: staleID, ElementRef: staleRef, Text: "stale",
	})
	if stale.Ready {
		t.Fatal("the second tab accepted a previous tab's element reference")
	}
	selected := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "tab-select", TabID: initial.ActiveTabID})
	if !selected.Ready || selected.TabState == nil || selected.TabState.ActiveTabID != initial.ActiveTabID {
		t.Fatalf("REST could not reselect the original tab: %+v", selected)
	}
	closed, err := sdk.CloseBrowserTab(ctx, session, other)
	if err != nil || len(closed.Tabs) != 1 || closed.ActiveTabID != initial.ActiveTabID {
		t.Fatalf("closing the second tab changed the original session: %+v, %v", closed, err)
	}
	_, err = sdk.SelectBrowserTab(ctx, session, other)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	_, err = sdk.CloseBrowserTab(ctx, session, initial.ActiveTabID)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
}

func testRESTBrowserPrint(t *testing.T, ctx context.Context, sdk *api.Client, client *api.Client, session api.BrowserReference, origin string) {
	t.Helper()
	tab, err := sdk.OpenBrowserTab(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigate", Address: origin + "/print-fixture"})
	if !view.Ready {
		t.Fatalf("open print fixture: %s", view.Message)
	}
	waitRESTBrowserElement(t, ctx, client, session.ID, "button", "Print ready")

	export, err := sdk.PrintBrowser(ctx, session, browser.PrintOptions{Landscape: true, Background: true})
	if err != nil || export.Size <= browser.PDFChunkBytes || export.SHA256 == "" {
		t.Fatalf("print export did not return a multi-chunk PDF: %+v, %v", export, err)
	}
	request := browser.PDFRead{SHA256: export.SHA256}
	view = callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "print-read", ReadPDF: &request})
	if !view.Ready || view.PDFChunk == nil || view.PDFChunk.PDFExport != export ||
		view.PDFChunk.Offset != 0 || len(view.PDFChunk.Data) != browser.PDFChunkBytes ||
		!bytes.HasPrefix(view.PDFChunk.Data, []byte("%PDF-")) {
		t.Fatalf("read first PDF chunk through REST: %s, ready=%v", view.Message, view.Ready)
	}
	data := append([]byte(nil), view.PDFChunk.Data...)
	for len(data) < export.Size {
		request.Offset = len(data)
		part, err := sdk.ReadBrowserPDF(ctx, session, request)
		expectedSize := min(browser.PDFChunkBytes, export.Size-request.Offset)
		if err != nil || part.PDFExport != export || part.Offset != request.Offset || len(part.Data) != expectedSize {
			t.Fatalf("read remaining PDF through REST at %d: %v", request.Offset, err)
		}
		data = append(data, part.Data...)
	}
	if len(data) != export.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != export.SHA256 {
		t.Fatal("reassembled PDF did not match its signed-session export metadata")
	}
	request.Offset = export.Size
	_, err = sdk.ReadBrowserPDF(ctx, session, request)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	request = browser.PDFRead{SHA256: strings.Repeat("0", 64)}
	_, err = sdk.ReadBrowserPDF(ctx, session, request)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	if _, err := sdk.CloseBrowserTab(ctx, session, tab.ActiveTabID); err != nil {
		t.Fatal(err)
	}
	replacement := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "print"})
	if !replacement.Ready || replacement.PDF == nil || replacement.PDF.SHA256 == export.SHA256 {
		t.Fatalf("the second tab did not produce a distinct PDF: %+v", replacement.PDF)
	}
	_, err = sdk.ReadBrowserPDF(ctx, session, browser.PDFRead{SHA256: export.SHA256})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
}

func testRESTBrowserHistoryPages(t *testing.T, ctx context.Context, sdk *api.Client, client *api.Client, session api.BrowserReference, origin string) {
	t.Helper()
	tab, err := sdk.OpenBrowserTab(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	address := origin + "/history-fixture"
	view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigate", Address: address})
	if !view.Ready {
		t.Fatalf("open history fixture: %s", view.Message)
	}
	waitRESTBrowserElement(t, ctx, client, session.ID, "button", "History ready")
	current, err := sdk.BrowserHistory(ctx, session)
	if err != nil || current.Before == "" || current.After != "" || len(current.Entries) != browser.MaxNavigationHistoryEntries ||
		current.Entries[len(current.Entries)-1].Address != address+"#22" {
		t.Fatalf("read current history page: %+v, %v", current, err)
	}

	view = callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigation-history", HistoryCursor: current.Before})
	if !view.Ready || view.History == nil || len(view.History.Entries) != 7 || view.History.Entries[0].Address != address ||
		view.History.Before != "" || view.History.After == "" {
		t.Fatalf("read older history page through REST: %+v", view)
	}
	rest, err := sdk.BrowserHistoryPage(ctx, session, view.History.After)
	if err != nil || !slices.Equal(rest.Entries, current.Entries) {
		t.Fatalf("page forward through REST: %+v, %v", rest, err)
	}

	if _, err := sdk.BrowserBack(ctx, session); err != nil {
		t.Fatal(err)
	}
	for {
		state, err := sdk.BrowserNavigation(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		if state.Address == address+"#21" {
			break
		}
		waitForRESTFixture(t, ctx)
	}
	_, err = sdk.BrowserHistoryPage(ctx, session, current.Before)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	if _, err := sdk.CloseBrowserTab(ctx, session, tab.ActiveTabID); err != nil {
		t.Fatal(err)
	}
	_, err = sdk.BrowserHistoryPage(ctx, session, current.Before)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
}

func testRESTBrowserViewport(t *testing.T, ctx context.Context, sdk *api.Client, client *api.Client, session api.BrowserReference) {
	t.Helper()
	initial, err := sdk.BrowserViewport(ctx, session)
	if err != nil || initial.Width == 0 || initial.Height == 0 {
		t.Fatalf("initial browser viewport: %+v, %v", initial, err)
	}
	want := browser.Viewport{Width: 516, Height: 372}
	view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "viewport-resize", Width: want.Width, Height: want.Height})
	if !view.Ready || view.Viewport == nil || *view.Viewport != want || len(view.Image) != 0 {
		t.Fatalf("resize did not return the requested viewport without a screenshot: %+v", view)
	}
	_, err = sdk.ResizeBrowserViewport(ctx, session, 1281, 372)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	measured, err := sdk.BrowserViewport(ctx, session)
	if err != nil || measured != want {
		t.Fatalf("rejected resize changed the current viewport: %+v, %v", measured, err)
	}
	frame, err := sdk.BrowserAction(ctx, api.BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "capture"}})
	if err != nil || !frame.Ready || len(frame.Image) == 0 || frame.Width != want.Width || frame.Height != want.Height {
		t.Fatalf("native capture did not use the new viewport: %dx%d, %s, %v", frame.Width, frame.Height, frame.Message, err)
	}
	restored, err := sdk.ResizeBrowserViewport(ctx, session, initial.Width, initial.Height)
	if err != nil || restored != initial {
		t.Fatalf("REST viewport restore: %+v, %v", restored, err)
	}
	view = callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "viewport"})
	if !view.Ready || view.Viewport == nil || *view.Viewport != initial {
		t.Fatalf("REST capability viewport did not reflect the REST resize: %+v", view)
	}
}

func testRESTBrowserNavigation(t *testing.T, ctx context.Context, sdk *api.Client, client *api.Client, session api.BrowserReference, origin string, requests *atomic.Int32) {
	t.Helper()
	waitNavigation := func(address string) browser.NavigationState {
		t.Helper()
		for {
			state, err := sdk.BrowserNavigation(ctx, session)
			if err != nil {
				t.Fatal(err)
			}
			if state.Address == address {
				return state
			}
			waitForRESTFixture(t, ctx)
		}
	}

	destination := origin + "/navigation"
	if view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigate", Address: destination}); !view.Ready {
		t.Fatalf("navigation fixture did not open: %s", view.Message)
	}
	state := waitNavigation(destination)
	view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigation"})
	if !state.CanGoBack || state.CanGoForward || !view.Ready || view.Navigation == nil || *view.Navigation != state {
		t.Fatalf("raw and typed REST navigation state differ: %+v vs %+v", view.Navigation, state)
	}
	history, err := sdk.BrowserHistory(ctx, session)
	if err != nil || len(history.Entries) < 2 || history.Entries[len(history.Entries)-2] != (browser.NavigationHistoryEntry{Offset: -1, Address: origin + "/"}) ||
		history.Entries[len(history.Entries)-1] != (browser.NavigationHistoryEntry{Address: destination}) {
		t.Fatalf("REST SDK history did not include the fixture navigation: %+v, %v", history, err)
	}
	historyView := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigation-history"})
	if !historyView.Ready || historyView.History == nil || historyView.History.Truncated != history.Truncated ||
		!slices.Equal(historyView.History.Entries, history.Entries) {
		t.Fatalf("raw and typed REST tab history differ: %+v vs %+v", historyView.History, history)
	}
	tabs, err := sdk.ListBrowserTabs(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := sdk.OpenBrowserTab(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	freshHistory, err := sdk.BrowserHistory(ctx, session)
	if err != nil || len(freshHistory.Entries) != 0 {
		t.Fatalf("the new tab exposed another tab's history: %+v, %v", freshHistory, err)
	}
	restored, err := sdk.CloseBrowserTab(ctx, session, fresh.ActiveTabID)
	if err != nil || restored.ActiveTabID != tabs.ActiveTabID {
		t.Fatalf("close fresh tab: %+v, %v", restored, err)
	}
	if _, err := sdk.BrowserBack(ctx, session); err != nil {
		t.Fatalf("back through REST SDK: %v", err)
	}
	if state := waitNavigation(origin + "/"); !state.CanGoForward {
		t.Fatalf("previous page is missing its forward entry: %+v", state)
	}
	if view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigation-forward"}); !view.Ready {
		t.Fatalf("forward through REST: %s", view.Message)
	}
	waitNavigation(destination)
	waitRESTBrowserElement(t, ctx, client, session.ID, "button", "Navigation ready")
	count := requests.Load()
	if _, err := sdk.ReloadBrowser(ctx, session); err != nil {
		t.Fatalf("reload through REST SDK: %v", err)
	}
	waitRESTBrowserElement(t, ctx, client, session.ID, "button", fmt.Sprintf("Navigation request %d", count+1))
	if view := callRESTBrowserAction(t, ctx, client, session.ID, browser.Command{Kind: "navigation-back"}); !view.Ready {
		t.Fatalf("restore the form fixture through REST: %s", view.Message)
	}
	waitNavigation(origin + "/")
}

func startPairedBrowserFixture(t *testing.T, ctx context.Context, chromium, originAddress string) (string, string) {
	t.Helper()
	renderer := startBrowserRendererFixture(t, ctx, chromium)
	permission := contract.NetworkPermissions{
		Schema: contract.NetworkVersion, Enabled: true,
		BrowserRenderer: renderer, LoopbackDestination: originAddress,
	}
	grants := []contract.AccessGrant{{Feature: "browser.connect", Scope: "limit", Addresses: []string{renderer, originAddress}}}
	scoped := startPairedFixture(t, ctx, contract.WorkerConfig{}, grants, func(ctx context.Context, worker contract.WorkerConfig) error {
		return runBrowserRelayFixture(ctx, worker, permission)
	})
	return scoped, renderer
}

func startBrowserRendererFixture(t *testing.T, ctx context.Context, chromium string) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	renderer := listener.Addr().String()
	rendererCtx, stopRenderer := context.WithCancel(ctx)
	rendererDone := make(chan error, 1)
	go func() {
		rendererDone <- browserrender.ServeRenderer(rendererCtx, listener, 480, 320, func(ctx context.Context, dial browserrender.ProxyDial, width, height int) (browserrender.Engine, error) {
			return browserrender.StartEngine(ctx, browserrender.EngineConfig{
				ChromiumPath: chromium, BubblewrapPath: "/usr/bin/bwrap", SocatPath: "/usr/bin/socat",
				Width: width, Height: height,
			}, dial)
		})
	}()
	t.Cleanup(func() {
		stopRenderer()
		if err := <-rendererDone; err != nil {
			t.Error(err)
		}
	})

	return renderer
}

func runBrowserRelayFixture(ctx context.Context, worker contract.WorkerConfig, permission contract.NetworkPermissions) error {
	client, err := remote.NewWorkerClient(worker)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	catalog := contract.NetworkCatalog{
		Schema: contract.NetworkVersion, Enabled: true, BrowserRenderer: permission.BrowserRenderer,
		Target: contract.FeatureTarget{Node: worker.Node, Fingerprint: remoteidentity.Fingerprint(worker.MachineKey), Generation: remote.Hash("test browser renderer")},
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	relayContext, cancel := context.WithCancel(ctx)
	var relays sync.WaitGroup
	defer relays.Wait()
	defer cancel()
	for {
		var tickets []contract.NetworkTicket
		if err := client.Call(ctx, "/v1/network-worker", catalog, &tickets); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		for _, ticket := range tickets {
			relays.Add(1)
			go func() {
				defer relays.Done()
				_ = client.ServeNetworkTCP(relayContext, ticket, permission)
			}()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func callRESTBrowserAction(t *testing.T, ctx context.Context, session *api.Client, id string, command browser.Command) browser.View {
	t.Helper()
	return callWorkflowCapability[browser.View](t, ctx, session, "dockpipe.browser.action", api.BrowserRequest{ID: id, Command: command})
}

func waitRESTBrowserElement(t *testing.T, ctx context.Context, session *api.Client, id, role, name string) (uint64, int) {
	t.Helper()
	for {
		view := callRESTBrowserAction(t, ctx, session, id, browser.Command{Kind: "snapshot-controls"})
		if view.Ready && view.Snapshot != nil {
			for _, element := range view.Snapshot.Elements {
				if element.Role == role && element.Name == name && element.Ref != 0 {
					return view.Snapshot.ID, element.Ref
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("missing browser element %q (%s)", name, role)
		case <-time.After(40 * time.Millisecond):
		}
	}
}
