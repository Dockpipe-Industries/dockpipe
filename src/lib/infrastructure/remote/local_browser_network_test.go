package remote

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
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
	monitor, err := StartLocalWorkflowMonitor(ctx, LocalWorkerFeatures{Browser: &LocalBrowserNetwork{
		Renderer: renderer.Addr().String(), Destination: allowed.Addr().String(),
	}}, "", func(_ context.Context, _ contract.Profile, _ string, _ io.Writer) contract.Result {
		t.Error("browser network should not execute a workflow")
		return contract.Result{}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer monitor.Close()

	catalog, err := monitor.Client.BrowserNetworkCatalog(ctx)
	if err != nil || len(catalog) != 1 || catalog[0].BrowserRenderer != renderer.Addr().String() {
		t.Fatalf("embedded broker did not publish the browser grant: %+v, %v", catalog, err)
	}
	target := catalog[0].Target
	conn, err := monitor.Client.DialNetworkTCP(ctx, target, allowed.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	marker := make([]byte, len("fixture"))
	if _, err := io.ReadFull(conn, marker); err != nil || string(marker) != "fixture" {
		t.Fatalf("the authorized broker relay did not reach its destination: %q, %v", marker, err)
	}
	if conn, err := monitor.Client.DialNetworkTCP(ctx, target, blocked.Addr().String()); err == nil {
		conn.Close()
		t.Fatal("broker admitted an ungranted destination")
	}
	target.Generation = Hash("stale browser generation")
	if conn, err := monitor.Client.DialNetworkTCP(ctx, target, allowed.Addr().String()); err == nil {
		conn.Close()
		t.Fatal("broker admitted a stale worker generation")
	}
}
