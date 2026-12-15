package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func inspectDesktopFixture(t *testing.T, root string, config contract.WorkerConfig) DesktopReadiness {
	t.Helper()

	if err := WritePrivate(filepath.Join(root, "worker.json"), config); err != nil {
		t.Fatal(err)
	}

	status, err := InspectDesktopReadiness(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), config.Token) ||
		strings.Contains(string(encoded), base64.StdEncoding.EncodeToString(config.MachinePrivateKey)) {
		t.Fatal("readiness disclosed a pairing credential")
	}

	return status
}

func TestDesktopReadinessVerifiesExactSelectedProfile(t *testing.T) {
	_, _, _, config, root, permissions, catalog := desktopFixture(t)
	other := remoteidentityMustNew(t)

	status := inspectDesktopFixture(t, root, config)
	if !status.Verified || !status.ViewReady || !status.InputReady || !status.ViewGranted || !status.InputGranted ||
		status.Node != config.Node || status.Endpoint != config.Endpoint || status.WorkerFingerprint != catalog.Target.Fingerprint ||
		status.BrokerFingerprint != remoteidentity.Fingerprint(config.BrokerKey) || status.ProviderArtifact != permissions.Provider.Artifact ||
		status.Epoch != catalog.Epoch || status.Instance != catalog.Target.Generation {
		t.Fatalf("missing signed provider proof: %+v", status)
	}

	differentWorker := config
	differentWorker.MachineKey = other.PublicKey
	differentWorker.MachinePrivateKey = other.PrivateKey
	differentBroker := config
	differentBroker.BrokerKey = other.PublicKey
	differentName := config
	differentName.Node = "another-worker"

	for name, profile := range map[string]contract.WorkerConfig{
		"same node different keys":   differentWorker,
		"same node different broker": differentBroker,
		"same keys different node":   differentName,
	} {
		t.Run(name, func(t *testing.T) {
			otherRoot := privateTestDirectory(t)
			if err := SaveDesktopPermissions(otherRoot, permissions); err != nil {
				t.Fatal(err)
			}

			result := inspectDesktopFixture(t, otherRoot, profile)
			if result.Verified || result.ViewReady || result.InputReady || result.Instance != "" || result.Detail == "" ||
				!result.ViewGranted || !result.InputGranted || result.ProviderArtifact != permissions.Provider.Artifact {
				t.Fatalf("unexpected unverified profile: %+v", result)
			}
		})
	}
}

func TestDesktopReadinessRequiresFreshMatchingProvider(t *testing.T) {
	broker, _, worker, config, root, permissions, catalog := desktopFixture(t)

	changed := permissions
	changed.Provider.Artifact = Hash("updated-image")
	if err := SaveDesktopPermissions(root, changed); err != nil {
		t.Fatal(err)
	}

	mismatch := inspectDesktopFixture(t, root, config)
	if !mismatch.Verified || mismatch.ViewReady || mismatch.InputReady || mismatch.ProviderArtifact != changed.Provider.Artifact ||
		mismatch.Instance != catalog.Target.Generation {
		t.Fatalf("accepted a previous provider image: %+v", mismatch)
	}

	restarted, err := NewDesktopCatalog(config, changed, Hash("new-instance"), true, false)
	if err != nil {
		t.Fatal(err)
	}
	exchange := contract.DesktopExchange{Schema: contract.DesktopVersion, Epoch: catalog.Epoch, Catalog: restarted}
	if _, err := worker.ExchangeDesktop(t.Context(), exchange); err != nil {
		t.Fatal(err)
	}

	ready := inspectDesktopFixture(t, root, config)
	if !ready.Verified || !ready.ViewReady || ready.InputReady || !ready.InputGranted ||
		ready.Instance == mismatch.Instance || ready.Instance != restarted.Target.Generation || ready.Epoch != catalog.Epoch {
		t.Fatalf("failed to separate input grant from live readiness after restart: %+v", ready)
	}

	broker.mutex.Lock()
	stale := broker.desktops.catalogs[config.Node]
	stale.ReceivedAt = time.Now().Add(-contract.DesktopCatalogFreshness)
	broker.desktops.catalogs[config.Node] = stale
	broker.mutex.Unlock()

	expired := inspectDesktopFixture(t, root, config)
	if !expired.Verified || expired.ViewReady || expired.InputReady || expired.Instance != "" {
		t.Fatalf("accepted an expired publication: %+v", expired)
	}

	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	if !broker.desktops.catalogs[config.Node].ReceivedAt.Equal(stale.ReceivedAt) || len(broker.desktops.records) != 0 {
		t.Fatal("readiness refreshed the publication or opened a session")
	}
}

func TestDesktopReadinessNoPublicationOrConnection(t *testing.T) {
	broker, _, _, config, root, _, _ := featureFixture(t)
	permissions := DesktopPermissions{
		Schema:   contract.DesktopVersion,
		Provider: contract.DesktopProvider{ID: "fixture.native", Version: "1", Artifact: Hash("fixture")},
		View:     true,
	}
	if err := SaveDesktopPermissions(root, permissions); err != nil {
		t.Fatal(err)
	}

	inactive := inspectDesktopFixture(t, root, config)
	if !inactive.Verified || inactive.ViewReady || inactive.InputReady || inactive.Instance != "" {
		t.Fatalf("inactive broker profile reported live: %+v", inactive)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/machine-challenge" {
			broker.ServeHTTP(w, request)
			return
		}
		http.Error(w, "untrusted response", http.StatusBadGateway)
	}))
	defer server.Close()
	config.Endpoint = server.URL
	untrusted := inspectDesktopFixture(t, root, config)
	if untrusted.Verified || !untrusted.ViewGranted || strings.Contains(untrusted.Detail, "untrusted response") {
		t.Fatalf("unsigned provider response accepted or reflected: %+v", untrusted)
	}

	server.Close()
	disconnected := inspectDesktopFixture(t, root, config)
	if disconnected.Verified || !disconnected.ViewGranted || disconnected.Detail == "" {
		t.Fatalf("unreachable broker hid grants: %+v", disconnected)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := InspectDesktopReadiness(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled inspection should propagate cancellation", err)
	}
}
