//go:build linux && (amd64 || arm64)

package application

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dockpipe/src/lib/domain/browser"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/browserrender"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	api "dockpipe/src/lib/sdk/workflowapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPPairedBrowserLifecycle(t *testing.T) {
	chromium := os.Getenv("DOCKPIPE_TEST_CHROMIUM")
	if chromium == "" {
		t.Skip("set DOCKPIPE_TEST_CHROMIUM to an installed Chromium executable")
	}
	const callerToken = "fixture-caller-token-000000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-operator-token-000000000000000")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	submitted := make(chan string, 1)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.Method == http.MethodPost {
			select {
			case submitted <- r.FormValue("note"):
			default:
			}
			_, _ = io.WriteString(w, "<p>Saved</p>")
			return
		}
		_, _ = io.WriteString(w, `<!doctype html><form method="post">
			<label for="note">Note</label><input id="note" name="note">
			<button type="submit">Save note</button></form>`)
	}))
	t.Cleanup(origin.Close)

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

	originAddress := strings.TrimPrefix(origin.URL, "http://")
	permission := contract.NetworkPermissions{
		Schema: contract.NetworkVersion, Enabled: true,
		BrowserRenderer: renderer, LoopbackDestination: originAddress,
	}
	grants := []contract.AccessGrant{{Feature: "browser.connect", Scope: "limit", Addresses: []string{renderer, originAddress}}}
	scoped := startMCPPairedFixture(t, ctx, contract.WorkerConfig{}, grants, func(ctx context.Context, worker contract.WorkerConfig) error {
		return runMCPBrowserRelayFixture(ctx, worker, permission)
	})

	workspace := t.TempDir()
	capabilities := filepath.Join(workspace, "capabilities.json")
	config := `{"enable":["browser"],"scoped_remote_state":"` + scoped + `"}`
	if err := os.WriteFile(capabilities, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	sdk := api.NewClient(endpoint, callerToken, nil)
	mcp := connectWorkflowMCP(t, ctx, endpoint, callerToken)
	defer mcp.Close()

	var catalogs []contract.NetworkCatalog
	for len(catalogs) == 0 {
		catalogs, err = sdk.BrowserCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) == 0 {
			select {
			case <-ctx.Done():
				t.Fatal("the paired renderer did not publish its catalog")
			case <-time.After(40 * time.Millisecond):
			}
		}
	}
	if len(catalogs) != 1 || catalogs[0].BrowserRenderer != renderer {
		t.Fatalf("unexpected renderer catalog: %+v", catalogs)
	}

	target := catalogs[0].Target
	stale := target
	stale.Generation = remote.Hash("stale browser generation")
	_, err = sdk.OpenBrowser(ctx, stale)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	session, err := sdk.OpenBrowser(ctx, target)
	if err != nil || session.ID == "" {
		t.Fatalf("open paired browser: %+v, %v", session, err)
	}

	view := callMCPBrowserAction(t, ctx, mcp, session.ID, browser.Command{Kind: "navigate", Address: origin.URL})
	if !view.Ready {
		t.Fatalf("navigate to worker fixture: %s", view.Message)
	}
	capture, err := sdk.BrowserAction(ctx, api.BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "capture"}})
	if err != nil || !capture.Ready || len(capture.Image) == 0 {
		t.Fatalf("capture through the REST SDK: ready=%t, bytes=%d, error=%v", capture.Ready, len(capture.Image), err)
	}
	snapshotID, note := waitMCPBrowserElement(t, ctx, mcp, session.ID, "textbox", "Note")
	view = callMCPBrowserAction(t, ctx, mcp, session.ID, browser.Command{
		Kind: "element-type", SnapshotID: snapshotID, ElementRef: note, Text: "paired MCP fixture",
	})
	if !view.Ready {
		t.Fatalf("type through MCP: %s", view.Message)
	}
	snapshotID, save := waitMCPBrowserElement(t, ctx, mcp, session.ID, "button", "Save note")
	view = callMCPBrowserAction(t, ctx, mcp, session.ID, browser.Command{
		Kind: "element-click", SnapshotID: snapshotID, ElementRef: save,
	})
	if !view.Ready {
		t.Fatalf("click through MCP: %s", view.Message)
	}
	select {
	case note := <-submitted:
		if note != "paired MCP fixture" {
			t.Fatalf("unexpected submitted note: %q", note)
		}
	case <-ctx.Done():
		t.Fatal("the fixture did not receive the form submission")
	}
	closed, err := sdk.CloseBrowser(ctx, session)
	if err != nil || closed != session {
		t.Fatalf("close paired browser: %+v, %v", closed, err)
	}
	_, err = sdk.BrowserAction(ctx, api.BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "capture"}})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
}

func runMCPBrowserRelayFixture(ctx context.Context, worker contract.WorkerConfig, permission contract.NetworkPermissions) error {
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

func callMCPBrowserAction(t *testing.T, ctx context.Context, session *mcp.ClientSession, id string, command browser.Command) browser.View {
	t.Helper()
	output := callWorkflowMCP[struct{ Result browser.View }](t, ctx, session, "dockpipe.browser.action", api.BrowserRequest{ID: id, Command: command})
	return output.Result
}

func waitMCPBrowserElement(t *testing.T, ctx context.Context, session *mcp.ClientSession, id, role, name string) (uint64, int) {
	t.Helper()
	for {
		view := callMCPBrowserAction(t, ctx, session, id, browser.Command{Kind: "snapshot-controls"})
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
