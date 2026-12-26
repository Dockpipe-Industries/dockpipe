package remote

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
)

func TestNetworkSessionReturn(t *testing.T) {
	broker, operator, worker, config, root, _, _ := featureFixture(t)
	t.Cleanup(broker.CloseNetworkRelays)
	permission := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true, ShareTLSTrust: true}
	if err := WritePrivate(filepath.Join(root, "network.json"), permission); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(filepath.Join(root, "worker.json"), config); err != nil {
		t.Fatal(err)
	}

	platform := &networkTrustPlatformFixture{
		securityFixturePlatform: &securityFixturePlatform{snapshot: osauth.Snapshot{LockKnown: true, SleepKnown: true}},
		anchors:                 networkTrustCertificates(t, 1, 0),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	ready := make(chan struct{}, 1)
	go func() {
		done <- runNetworkWorkerWithPlatform(ctx, root, config, worker, func() error {
			select {
			case ready <- struct{}{}:
				return nil
			default:
				return errors.New("duplicate readiness")
			}
		}, platform, networkTrustRefresh)
	}()

	var previous contract.FeatureTarget
	for cycle := 0; cycle < 3; cycle++ {
		for {
			select {
			case err := <-done:
				t.Fatalf("worker exited before cycle %d: %v", cycle, err)
			case <-ctx.Done():
				t.Fatal("missing new generation", cycle)
			case <-time.After(50 * time.Millisecond):
			}

			catalogs, err := operator.NetworkCatalog(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(catalogs) == 1 && catalogs[0].Target.Generation != previous.Generation {
				if catalogs[0].TLSTrust == nil || catalogs[0].TLSTrust.Count != 1 {
					t.Fatal("fresh generation lacks shared TLS trust")
				}

				current := catalogs[0].Target
				if cycle > 0 && (current.Node != previous.Node || current.Fingerprint != previous.Fingerprint) {
					t.Fatal("worker identity changed")
				}
				previous = current
				break
			}
		}

		if cycle == 2 {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			stream, err := operator.DialNetworkTCP(ctx, previous, listener.Addr().String())
			if err != nil {
				t.Fatal("fresh route unusable", err)
			}
			stream.Close()
		}

		platform.mutex.Lock()
		if cycle == 1 {
			platform.snapshot.SleepGeneration++
		} else {
			platform.snapshot.Locked = true
		}
		platform.mutex.Unlock()

		select {
		case err := <-done:
			t.Fatal("lost worker on OS transition", err)
		case <-time.After(600 * time.Millisecond):
		}
		if cycle == 0 {
			platform.mutex.Lock()
			platform.snapshot.Locked = false
			platform.mutex.Unlock()
		}
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(ready) != 1 {
		t.Fatal("expected a single ready record")
	}
}

type observedNetworkPlatform struct {
	*networkTrustPlatformFixture
	sampled chan struct{}
}

func (platform *observedNetworkPlatform) Snapshot(ctx context.Context) (osauth.Snapshot, error) {
	sample, err := platform.networkTrustPlatformFixture.Snapshot(ctx)
	select {
	case platform.sampled <- struct{}{}:
	default:
	}

	return sample, err
}

func TestNetworkSessionReturnDenials(t *testing.T) {
	for _, reason := range []string{"unknown", "switched", "grant", "pairing", "trust"} {
		t.Run(reason, func(t *testing.T) {
			broker, operator, worker, config, root, _, _ := featureFixture(t)
			t.Cleanup(broker.CloseNetworkRelays)
			permission := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true, ShareTLSTrust: reason == "trust"}
			if err := WritePrivate(filepath.Join(root, "network.json"), permission); err != nil {
				t.Fatal(err)
			}
			if err := WritePrivate(filepath.Join(root, "worker.json"), config); err != nil {
				t.Fatal(err)
			}

			platform := &networkTrustPlatformFixture{
				securityFixturePlatform: &securityFixturePlatform{snapshot: osauth.Snapshot{
					SessionID: "original", LockKnown: true, Locked: true, SleepKnown: true,
				}},
				trustError: errors.New("missing trust"),
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			done := make(chan error, 1)
			observed := &observedNetworkPlatform{networkTrustPlatformFixture: platform, sampled: make(chan struct{}, 1)}
			go func() {
				done <- runNetworkWorkerWithPlatform(ctx, root, config, worker, nil, observed, networkTrustRefresh)
			}()

			select {
			case err := <-done:
				t.Fatal("did not wait for unlock", err)
			case <-observed.sampled:
			case <-ctx.Done():
				t.Fatal("worker failed to sample login")
			}
			if reason == "grant" {
				permission.Enabled = false
				if err := WritePrivate(filepath.Join(root, "network.json"), permission); err != nil {
					t.Fatal(err)
				}
			}
			if reason == "pairing" {
				changed := config
				changed.Node = "replacement"
				if err := WritePrivate(filepath.Join(root, "worker.json"), changed); err != nil {
					t.Fatal(err)
				}
			}

			platform.mutex.Lock()
			platform.snapshot.Locked = false
			if reason == "switched" {
				platform.snapshot.SessionID = "other"
			}
			if reason == "unknown" {
				platform.snapshot.LockKnown = false
			}
			platform.mutex.Unlock()

			if reason == "unknown" || reason == "switched" {
				select {
				case err := <-done:
					t.Fatal("did not remain suspended", err)
				case <-time.After(800 * time.Millisecond):
				}
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			} else if err := <-done; err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("expected authority failure", err)
			}

			catalogs, err := operator.NetworkCatalog(context.Background())
			if err != nil || len(catalogs) != 0 {
				t.Fatal("unexpected publication", catalogs, err)
			}
		})
	}
}
