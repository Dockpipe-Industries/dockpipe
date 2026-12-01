package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

func TestPreviewBrowserUsesSignedScopedRelay(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("the preview worker fixture requires Git")
	}

	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	scratch := filepath.Join(t.TempDir(), "state")
	if err := remote.PrivateDirectory(scratch); err != nil {
		t.Fatal(err)
	}
	worker, err := createPreviewResources(scratch)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.browser.close()

	var localHits atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		localHits.Add(1)
		_, _ = writer.Write([]byte("this direct origin must remain private"))
	}))
	defer origin.Close()

	var redirectsServed atomic.Int64
	fixtureHandler := worker.browser.server.Handler
	worker.browser.server.Handler = http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/denied-redirect" {
			http.Redirect(writer, request, origin.URL, http.StatusFound)
			redirectsServed.Add(1)
			return
		}
		fixtureHandler.ServeHTTP(writer, request)
	})
	broker, invitation, err := createFixture(scratch, server.URL, worker)
	if err != nil {
		t.Fatal(err)
	}
	invitation.TestCertificate = server.Certificate().Raw
	handler, err := qrPairing(scratch, invitation, previewResourceRoutes(broker, inventoryOnly(broker)))
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", handler)
	if err := worker.start(ctx, server.URL, invitation.BrokerKey, server.Certificate()); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(filepath.Join(scratch, pairingName))
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := network.Connect(ctx, code)
	if err != nil {
		t.Fatal(err)
	}

	target := awaitPreviewBrowserTarget(t, ctx, session)
	address := "http://" + worker.browser.address()
	page, err := session.LoadMobileBrowserPage(ctx, target, address+"/")
	if err != nil || page.Title != "Dockpipe Browser preview" ||
		!strings.Contains(page.Text, "paired worker's private loopback") || len(page.Links) != 1 ||
		page.Links[0].URL != address+"/details" {
		t.Fatalf("fixture page %+v, error %v", page, err)
	}
	linked, err := session.LoadMobileBrowserPage(ctx, target, page.Links[0].URL)
	if err != nil || !strings.Contains(linked.Text, "granted Dockpipe TCP relay") {
		t.Fatalf("linked page %+v, error %v", linked, err)
	}
	redirected, err := session.LoadMobileBrowserPage(ctx, target, address+"/redirect")
	if err != nil || redirected.URL != linked.URL || redirected.Text != linked.Text {
		t.Fatalf("redirected page %+v, error %v", redirected, err)
	}
	if _, err := session.LoadMobileBrowserPage(ctx, target, address+"/denied-redirect"); err == nil ||
		redirectsServed.Load() != 1 || localHits.Load() != 0 {
		t.Fatalf("denied redirect received %d fixture hits and %d ungranted origin hits, error %v",
			redirectsServed.Load(), localHits.Load(), err)
	}

	if _, err := session.LoadMobileBrowserPage(ctx, target, origin.URL); err == nil || localHits.Load() != 0 {
		t.Fatalf("denied destination produced %d local hits, error %v", localHits.Load(), err)
	}
	stale := target
	stale.Generation = remote.Hash("previous worker generation")
	if _, err := session.LoadMobileBrowserPage(ctx, stale, address); err == nil {
		t.Fatal("an old worker generation retained browser access")
	}
	if staleProxy, err := session.StartBrowserProxy(ctx, stale, address); err == nil {
		staleProxy.Close()
		t.Fatal("an old worker generation opened an interactive browser proxy")
	}

	open, detach := context.WithCancel(ctx)
	proxy, err := session.StartBrowserProxy(open, target, address+"/interactive")
	detach()
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()

	testInteractiveBrowserProxy(t, ctx, proxy, address, origin.URL)
	if localHits.Load() != 0 {
		t.Fatalf("denied interactive destination produced %d local hits", localHits.Load())
	}
	if !proxy.Active() {
		t.Fatal("browser proxy closed before sign-out")
	}
	if err := session.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := session.LoadMobileBrowserPage(ctx, target, address); err == nil {
		t.Fatal("a signed-out client retained browser access")
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for proxy.Active() {
		select {
		case <-ctx.Done():
			t.Fatal("a signed-out client retained its browser proxy")
		case <-ticker.C:
		}
	}
}

func testInteractiveBrowserProxy(t *testing.T, ctx context.Context, proxy *network.BrowserProxy, address, denied string) {
	t.Helper()

	endpoint := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", proxy.Port)}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(endpoint)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Jar: jar}

	check := func(client *http.Client, method, uri, body, want string, status int) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, method, uri, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		result, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer result.Body.Close()
		content, err := io.ReadAll(io.LimitReader(result.Body, 4096))
		if err != nil || result.StatusCode != status || !strings.Contains(string(content), want) {
			t.Fatalf("interactive proxy response: status %d, body %q, error %v", result.StatusCode, content, err)
		}
	}

	check(client, http.MethodGet, address+"/interactive", "", "proxy authentication required", http.StatusProxyAuthRequired)
	authorizedEndpoint := *endpoint
	authorizedEndpoint.User = url.UserPassword("dockpipe", proxy.Password)
	authorizedTransport := &http.Transport{Proxy: http.ProxyURL(&authorizedEndpoint)}
	defer authorizedTransport.CloseIdleConnections()
	authorized := &http.Client{Transport: authorizedTransport, Jar: jar}
	check(authorized, http.MethodGet, address+"/interactive", "", "Loading script", http.StatusOK)
	check(authorized, http.MethodGet, address+"/interactive.js", "", "Script ran through Dockpipe", http.StatusOK)
	check(authorized, http.MethodPost, address+"/interactive", "verification=dockpipe", "form and cookie verified", http.StatusOK)
	check(authorized, http.MethodGet, denied, "", "remote HTTP destination unavailable", http.StatusBadGateway)
}

func awaitPreviewBrowserTarget(t *testing.T, ctx context.Context, session *network.Session) contract.FeatureTarget {
	t.Helper()

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		catalog, err := session.MobileBrowserCatalog(ctx)
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if len(catalog) == 1 && catalog[0].Target.Node == previewWorkerName {
			return catalog[0].Target
		}
		select {
		case <-ctx.Done():
			t.Fatalf("catalog never returned the granted Browser worker: %+v", catalog)
		case <-ticker.C:
		}
	}
}
