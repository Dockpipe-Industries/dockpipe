package remote

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
)

func TestTransientNetworkDialRequiresPositiveEvidence(t *testing.T) {
	dial := func(cause error) error {
		return &url.Error{Op: "Post", Err: &net.OpError{Op: "dial", Err: cause}}
	}

	for _, err := range []error{
		dial(os.NewSyscallError("connect", dialConnectionRefused)),
		fmt.Errorf("remote connection failed: %w", dial(dialNetworkUnreachable)),
		dial(&net.DNSError{IsTemporary: true}),
	} {
		if !transientNetworkDial(err) {
			t.Errorf("missed failed dial %v", err)
		}
	}

	for _, err := range []error{
		context.Canceled, context.DeadlineExceeded, io.ErrUnexpectedEOF,
		ErrMachineAdmissionRejected, errNetworkTrustChanged, errNetworkSessionUnavailable,
		&HTTPError{StatusCode: 403}, &HTTPError{StatusCode: 503},
		&url.Error{Err: io.EOF},
		&url.Error{Err: &net.OpError{Op: "read", Err: dialConnectionReset}},
		dial(x509.UnknownAuthorityError{}), dial(errors.New("unknown")),
		dial(&net.DNSError{IsNotFound: true}), dial(syscall.EACCES),
		errors.Join(errNetworkGrantUnavailable, dial(dialConnectionRefused)),
	} {
		if transientNetworkDial(err) {
			t.Errorf("unsafe recovery for %v", err)
		}
	}
}

func TestNetworkRecoveryBackoffAndFences(t *testing.T) {
	var delay time.Duration
	for _, seconds := range []int{1, 2, 4, 8, 16, 30, 30} {
		delay = nextNetworkDelay(delay)
		if delay != time.Duration(seconds)*time.Second {
			t.Fatalf("unexpected delay %s", delay)
		}
	}

	for _, reason := range []string{"cancel", "grant", "lock", "sleep", "elapsed"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := privateTestDirectory(t)
				grant := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true}
				path := filepath.Join(root, "network.json")
				if err := WritePrivate(path, grant); err != nil {
					t.Fatal(err)
				}

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				platform := &securityFixturePlatform{snapshot: osauth.Snapshot{LockKnown: true, SleepKnown: true}}
				fence := NewDesktopSessionFence(platform)
				if err := fence.Check(ctx); err != nil {
					t.Fatal(err)
				}

				start := time.Now()
				done := make(chan error, 1)
				go func() {
					session := networkSession{root: root, frozen: grant, checkSession: fence.Check, delay: delay}
					done <- session.waitForRecovery(ctx)
				}()
				synctest.Wait()

				var want error
				elapsed := 250 * time.Millisecond
				switch reason {
				case "cancel":
					cancel()
					want = context.Canceled
					elapsed = 0
				case "grant":
					changed := grant
					changed.Enabled = false
					if err := WritePrivate(path, changed); err != nil {
						t.Fatal(err)
					}
					want = errNetworkGrantUnavailable
				case "lock":
					platform.mutex.Lock()
					platform.snapshot.Locked = true
					platform.mutex.Unlock()
					want = errNetworkSessionUnavailable
				case "sleep":
					platform.mutex.Lock()
					platform.snapshot.SleepGeneration++
					platform.mutex.Unlock()
					want = errNetworkSessionUnavailable
				case "elapsed":
					elapsed = delay
				}

				if err := <-done; !errors.Is(err, want) || time.Since(start) != elapsed {
					t.Fatalf("got %v after %s, want %v after %s", err, time.Since(start), want, elapsed)
				}
			})
		})
	}
}

func TestNetworkRecoveryAdvertisesFreshGeneration(t *testing.T) {
	broker, operator, worker, config, root, _, catalog := featureFixture(t)
	t.Cleanup(broker.CloseNetworkRelays)
	grant := contract.NetworkPermissions{Schema: contract.NetworkVersion, Enabled: true, ShareTLSTrust: true}
	if err := WritePrivate(filepath.Join(root, "network.json"), grant); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(filepath.Join(root, "worker.json"), config); err != nil {
		t.Fatal(err)
	}

	transport := worker.HTTP.Transport
	outage := make(chan struct{})
	published := make(chan struct{}, 2)
	exchanges := 0
	worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/v1/network-worker" {
			return transport.RoundTrip(request)
		}

		exchanges++
		if exchanges == 2 {
			close(outage)
			return nil, &net.OpError{Op: "dial", Err: dialConnectionRefused}
		}

		response, err := transport.RoundTrip(request)
		if err == nil && (exchanges == 1 || exchanges == 3) {
			published <- struct{}{}
		}
		return response, err
	})

	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	platform := &networkTrustPlatformFixture{
		securityFixturePlatform: &securityFixturePlatform{snapshot: osauth.Snapshot{LockKnown: true, SleepKnown: true}},
		anchors:                 networkTrustCertificates(t, 1, 0),
	}
	// Keep the first periodic sample in flight across the failed exchange.
	// Ending one advertisement must not invalidate the worker's login.
	samples := 0
	platform.beforeSample = func(sample context.Context) {
		samples++
		if samples != 2 {
			return
		}

		select {
		case <-outage:
		case <-sample.Done():
			return
		}
		pause(sample, 100*time.Millisecond)
	}

	done := make(chan error, 1)
	go func() {
		fence := NewDesktopSessionFence(platform)
		done <- runNetworkWorkerSession(ctx, root, config, worker, nil, fence.Check, platform, networkTrustRefresh, true)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	readTarget := func() contract.FeatureTarget {
		t.Helper()
		select {
		case <-published:
		case err := <-done:
			t.Fatalf("stopped before advertisement: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}

		catalog, err := operator.NetworkCatalog(ctx)
		if err != nil || len(catalog) != 1 {
			t.Fatalf("catalog unavailable: %v", err)
		}
		if catalog[0].TLSTrust == nil || catalog[0].TLSTrust.State != "ready" {
			t.Fatal("shared TLS trust was not published")
		}
		return catalog[0].Target
	}

	first := readTarget()
	select {
	case <-outage:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	catalog.Roots[0].Terminal = true
	terminal := terminalWorkerService{client: worker, catalog: catalog}
	if _, err := terminal.exchange(ctx); err != nil {
		t.Fatalf("independent Terminal exchange failed: %v", err)
	}

	second := readTarget()
	if first.Generation == second.Generation || first.Node != second.Node || first.Fingerprint != second.Fingerprint {
		t.Fatal("recovery must replace only the generation")
	}

	if conn, err := operator.DialNetworkTCP(ctx, first, "127.0.0.1:8080"); err == nil {
		conn.Close()
		t.Fatal("old generation still accepted a TCP open")
	}

	changed := config
	changed.Token = Hash("replacement")
	if err := WritePrivate(filepath.Join(root, "worker.json"), changed); err != nil {
		t.Fatal(err)
	}
	if verifyNetworkPairing(root, config, worker) == nil {
		t.Fatal("accepted a changed pairing")
	}
}
