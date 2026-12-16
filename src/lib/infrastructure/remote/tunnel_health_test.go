package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func inspectTunnel(t *testing.T, admin *Client) contract.TunnelHealth {
	t.Helper()
	var health contract.TunnelHealth
	if err := admin.Call(t.Context(), contract.TunnelHealthPath, struct{}{}, &health); err != nil {
		t.Fatal(err)
	}
	return health
}

func TestTunnelHealthSeparatesSignedPublicReachabilityFromConnectorAndWorkerPresence(t *testing.T) {
	root, broker, admin, _ := testBroker(t)
	if health := inspectTunnel(t, admin); health.Connector != "unconfigured" || health.Public != "unknown" || health.CanRecover {
		t.Fatal(health)
	}

	// Return through the same broker to exercise the lock boundary of the
	// signed challenge, then simulate a provider outage without stopping it.
	var outage atomic.Bool
	public := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if outage.Load() {
			http.Error(w, "error code: 1033\nprivate request information", 530)
			return
		}
		broker.ServeHTTP(w, request)
	}))
	defer public.Close()
	public.Client().Timeout = 2 * time.Second

	identity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	key := broker.state.Identity.PublicKey
	broker.edge = newEdgeSupervisor(t.Context(), root, contract.EdgeConfig{Endpoint: public.URL}, func(ctx context.Context, endpoint string) error {
		return probeEdgePublic(ctx, endpoint, key, public.Client())
	})
	broker.state.Nodes["paired"] = Enrollment{TokenHash: Hash("token"), MachineKey: identity.PublicKey}
	catalog := contract.FeatureCatalog{
		Target:     contract.FeatureTarget{Node: "paired", Fingerprint: remoteidentity.Fingerprint(identity.PublicKey)},
		ReceivedAt: time.Now(),
	}
	broker.features.catalogs["paired"] = catalog
	broker.mutex.Unlock()

	healthy := inspectTunnel(t, admin)
	if healthy.Public != "verified" || healthy.LastVerified == "" || healthy.LiveWorkers != 1 || healthy.Connector != "stopped" {
		t.Fatal(healthy)
	}

	outage.Store(true)
	broker.mutex.Lock()
	catalog.ReceivedAt = time.Now().Add(-2 * contract.FeatureCatalogFreshness)
	broker.features.catalogs["paired"] = catalog
	broker.mutex.Unlock()

	failed := inspectTunnel(t, admin)
	if failed.Public != "failed" || failed.LastVerified != healthy.LastVerified || failed.LiveWorkers != 0 || failed.CanRecover {
		t.Fatal(failed)
	}
	if !strings.Contains(failed.Failure, "HTTP 530 (error 1033)") || strings.Contains(failed.Failure, "private") {
		t.Fatal(failed.Failure)
	}
}

func TestTunnelManagementRequiresOSAuthority(t *testing.T) {
	_, _, admin, server := testBroker(t)
	raw, err := NewClient(server.URL, admin.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.HTTP.CloseIdleConnections()

	for _, path := range []string{contract.TunnelHealthPath, contract.TunnelPlanPath, contract.TunnelRecoverPath} {
		if err := raw.Call(t.Context(), path, struct{}{}, nil); err == nil || contract.OperatorScope(path) == "" {
			t.Fatal("missing OS authority protection", path, err)
		}
	}
}
