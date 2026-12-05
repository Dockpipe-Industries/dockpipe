package remote

import (
	"context"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func TestLocalBrowserNetworkEnforcesExactGrant(t *testing.T) {
	renderer, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	allowed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer allowed.Close()
	blocked, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	go func() {
		conn, err := allowed.Accept()
		if err == nil {
			defer conn.Close()
			_, _ = io.WriteString(conn, "fixture")
		}
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	features := LocalWorkerFeatures{Browser: &LocalBrowserNetwork{
		Renderer: renderer.Addr().String(), Destination: allowed.Addr().String(),
	}}
	if terminalSupported() {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		// Exercise the shared worker root with the executable workflow fallback.
		features.Terminal = &LocalTerminal{
			Workspace: t.TempDir(), Profile: &TerminalProfile{Executable: executable}, Environment: []string{},
		}
	}
	monitor, err := StartLocalWorkflowMonitor(ctx, features, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer monitor.Close()

	catalog, err := monitor.Client.BrowserNetworkCatalog(ctx)
	if err != nil || len(catalog) != 1 || catalog[0].BrowserRenderer != renderer.Addr().String() {
		t.Fatalf("embedded broker did not publish the browser grant: %+v, %v", catalog, err)
	}
	target := catalog[0].Target
	conn, err := monitor.Client.DialNetworkTCP(ctx, target, blocked.Addr().String())
	if conn != nil {
		conn.Close()
	}
	if !IsAccessDenied(err) {
		t.Fatalf("expected a policy denial for the ungranted destination, got %v", err)
	}

	stale := target
	stale.Generation = Hash("stale browser generation")
	conn, err = monitor.Client.DialNetworkTCP(ctx, stale, allowed.Addr().String())
	if conn != nil {
		conn.Close()
	}
	if !IsAuthenticatedRejection(err) {
		t.Fatalf("expected a signed rejection for the stale generation, got %v", err)
	}

	conn, err = monitor.Client.DialNetworkTCP(ctx, target, allowed.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	marker := make([]byte, len("fixture"))
	if _, err := io.ReadFull(conn, marker); err != nil || string(marker) != "fixture" {
		t.Fatalf("the authorized broker relay did not reach its destination: %q, %v", marker, err)
	}
}
