package desktopviewer

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestMobileDesktopScopedEncryptedViewAndCleanup(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()

	session, worker, catalog := mobileDesktopFixture(t, ctx, true)
	targets, err := Targets(ctx, session)
	if err != nil || len(targets) != 1 || targets[0].Target != catalog.Target ||
		targets[0].Provider != catalog.Provider || targets[0].Epoch != catalog.Epoch || !targets[0].Input {
		t.Fatalf("scoped desktop discovery: %+v, %v", targets, err)
	}

	workerResult := make(chan error, 1)
	go func() { workerResult <- serveDesktopFixture(ctx, worker, catalog, "view", nil, nil) }()
	desktop, err := Start(ctx, session, targets[0], "view", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()

	frame := awaitDesktopFixtureFrame(t, ctx, desktop, workerResult)
	if frame.Width != 2 || frame.Height != 2 || !bytes.Equal(frame.Pixels[:4], []byte{193, 111, 17, 255}) {
		t.Fatalf("desktop frame changed: %+v", frame)
	}
	frame.Pixels[0] = 0
	waited, err := desktop.WaitFrameAfter(ctx, 0)
	if err != nil || len(waited.Pixels) == 0 || waited.Pixels[0] != 193 {
		t.Fatalf("another reader modified the cached frame: %v", err)
	}
	waited.Pixels[0] = 0
	if immediate := desktop.FrameAfter(0); len(immediate.Pixels) == 0 || immediate.Pixels[0] != 193 {
		t.Fatal("a waiting reader modified the cached frame")
	}
	if next := desktop.FrameAfter(frame.Sequence); next.Sequence != 0 {
		t.Fatalf("same frame returned again: %d", next.Sequence)
	}
	if desktop.Status().Control || desktop.SendInput([]Input{{Kind: "key", HIDUsage: 4, Down: true}}) == nil || desktop.ReleaseInput() == nil {
		t.Fatal("default View session accepted control on a control-capable desktop")
	}

	desktop.Close()
	if frame := desktop.FrameAfter(0); frame.Sequence != 0 {
		t.Fatal("desktop retained pixels after disconnect")
	}
	select {
	case <-ctx.Done():
		t.Fatal("worker did not receive an exact close directive")
	case err := <-workerResult:
		if err != nil {
			t.Fatal(err)
		}
	}

	if message := awaitDesktopFixtureClosed(t, ctx, desktop).Message; message != "Desktop disconnected." {
		t.Fatalf("desktop cleanup was not confirmed: %s", message)
	}
}

func TestMobileDesktopScopedEncryptedControlAndRelease(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()

	session, worker, catalog := mobileDesktopFixture(t, ctx, true)
	targets, err := Targets(ctx, session)
	if err != nil || len(targets) != 1 || !targets[0].Input {
		t.Fatalf("control capability was not published: %+v, %v", targets, err)
	}

	workerResult := make(chan error, 1)
	workerChannel := make(chan net.Conn, 1)
	viewerDisconnected := make(chan struct{})
	go func() {
		workerResult <- serveDesktopFixture(ctx, worker, catalog, "control", func(connection net.Conn) {
			workerChannel <- connection
		}, viewerDisconnected)
	}()
	desktop, err := Start(ctx, session, targets[0], "control", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()

	awaitDesktopFixtureFrame(t, ctx, desktop, workerResult)
	if !desktop.Status().Control {
		t.Fatal("authenticated control session did not expose input")
	}
	var connection net.Conn
	select {
	case <-ctx.Done():
		t.Fatal("worker did not finish binding")
	case connection = <-workerChannel:
	}

	if err := desktop.SendInput([]Input{{Kind: "key", HIDUsage: 4, Down: true}, {Kind: "move", X: 2}}); err == nil {
		t.Fatal("invalid input batch was accepted")
	}
	inputs := []Input{
		{Kind: "button", X: 0.25, Y: 0.5, Button: 0, Down: true},
		{Kind: "move", X: 0.75, Y: 0.25},
		{Kind: "scroll", X: 0.75, Y: 0.25, ScrollX: -120, ScrollY: 120},
		{Kind: "key", HIDUsage: 225, Down: true},
		{Kind: "key", HIDUsage: 4, Down: true},
	}
	if err := desktop.SendInput(inputs); err != nil {
		t.Fatal(err)
	}
	if err := desktop.ReleaseInput(); err != nil {
		t.Fatal(err)
	}
	if err := desktop.SendInput([]Input{{Kind: "key", HIDUsage: 5, Down: true}}); err != nil {
		t.Fatal(err)
	}

	expected := []string{
		`{"button":0,"down":true,"kind":"button","sequence":1,"x":0.25,"y":0.5}`,
		`{"kind":"move","sequence":2,"x":0.75,"y":0.25}`,
		`{"kind":"scroll","scroll_x":-120,"scroll_y":120,"sequence":3,"x":0.75,"y":0.25}`,
		`{"down":true,"hid_usage":225,"kind":"key","sequence":4}`,
		`{"down":true,"hid_usage":4,"kind":"key","sequence":5}`,
		`{"button":0,"down":false,"kind":"button","sequence":6,"x":0.75,"y":0.25}`,
		`{"down":false,"hid_usage":4,"kind":"key","sequence":7}`,
		`{"down":false,"hid_usage":225,"kind":"key","sequence":8}`,
		`{"down":true,"hid_usage":5,"kind":"key","sequence":9}`,
	}
	sequence := uint64(4)
	for _, want := range expected {
		for {
			kind, payload, err := readDesktopEnvelope(connection, sequence, 4096)
			sequence++
			if kind == desktopHeartbeat && len(payload) == 0 && err == nil {
				continue
			}
			if err != nil || kind != desktopInput || string(payload) != want {
				t.Fatalf("expected physical desktop input %s, got kind %d, %s, %v", want, kind, payload, err)
			}
			break
		}
	}

	desktop.Close()
	if desktop.Status().Control || desktop.SendInput(inputs) == nil {
		t.Fatal("closed control session accepted input")
	}
	if err := connection.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		kind, payload, err := readDesktopEnvelope(connection, sequence, 4096)
		sequence++
		if err != nil {
			var networkError net.Error
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil ||
				(errors.As(err, &networkError) && networkError.Timeout()) {
				t.Fatal("viewer left the control relay open while the worker held a key")
			}
			break
		}
		if kind != desktopHeartbeat || len(payload) != 0 {
			t.Fatal("viewer sent input after disconnect")
		}
	}
	close(viewerDisconnected)
	select {
	case <-ctx.Done():
		t.Fatal("worker did not receive a close directive")
	case err := <-workerResult:
		if err != nil {
			t.Fatal(err)
		}
	}
	if message := awaitDesktopFixtureClosed(t, ctx, desktop).Message; message != "Desktop disconnected." {
		t.Fatalf("desktop cleanup was not confirmed: %s", message)
	}
}

type desktopTestTransport func(*http.Request) (*http.Response, error)

func (transport desktopTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestMobileDesktopKeepsControlAfterOneSlowRenewal(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()

	session, worker, catalog := mobileDesktopFixture(t, ctx, true)
	transport := session.HTTP.Transport.(*http.Transport)
	t.Cleanup(transport.CloseIdleConnections)

	var delayPulse atomic.Bool
	failedPulse := make(chan time.Time, 1)
	recovered := make(chan time.Time, 1)
	var desktop *Viewer
	session.HTTP.Transport = desktopTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/v1/desktop-pulse" {
			return transport.RoundTrip(request)
		}

		if delayPulse.Swap(false) {
			<-request.Context().Done()
			desktop.mutex.Lock()
			previousLease := desktop.lease
			desktop.mutex.Unlock()
			failedPulse <- previousLease
			return nil, request.Context().Err()
		}

		response, err := transport.RoundTrip(request)
		if err == nil && response.StatusCode == http.StatusOK {
			select {
			case previousLease := <-failedPulse:
				recovered <- previousLease
			default:
			}
		}
		return response, err
	})

	targets, err := Targets(ctx, session)
	if err != nil || len(targets) != 1 {
		t.Fatalf("desktop discovery: %+v, %v", targets, err)
	}

	workerResult := make(chan error, 1)
	go func() { workerResult <- serveDesktopFixture(ctx, worker, catalog, "control", nil, nil) }()
	desktop, err = Start(ctx, session, targets[0], "control", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()
	awaitDesktopFixtureFrame(t, ctx, desktop, workerResult)
	delayPulse.Store(true)

	var previousLease time.Time
	select {
	case previousLease = <-recovered:
	case err := <-workerResult:
		t.Fatalf("the session ended after one renewal timeout: %v, %+v", err, desktop.Status())
	case <-ctx.Done():
		t.Fatalf("the desktop never retried its renewal: %+v", desktop.Status())
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		desktop.mutex.Lock()
		applied := desktop.lease.After(previousLease)
		desktop.mutex.Unlock()
		if applied {
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("the recovered lease was never applied")
		}
	}
	if status := desktop.Status(); status.State != "running" || !status.Control {
		t.Fatalf("the existing control session did not survive: %+v", status)
	}

	desktop.Close()
	if message := awaitDesktopFixtureClosed(t, ctx, desktop).Message; message != "Desktop disconnected." {
		t.Fatalf("desktop cleanup was not confirmed: %s", message)
	}
}

func TestMobileDesktopControlRejectsForgedCapability(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()

	session, worker, catalog := mobileDesktopFixture(t, ctx, false)
	targets, err := Targets(ctx, session)
	if err != nil || len(targets) != 1 || targets[0].Input || !catalog.Input {
		t.Fatalf("unexpected view-only catalog: %+v, %v", targets, err)
	}
	if _, err := Start(ctx, session, targets[0], "control", time.Time{}); err == nil {
		t.Fatal("view-only target accepted an explicit control request")
	}

	forged := targets[0]
	forged.Input = true
	desktop, err := Start(ctx, session, forged, "control", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()
	status := awaitDesktopFixtureClosed(t, ctx, desktop)
	if status.Control || status.Message != "this desktop does not grant input control" {
		t.Fatalf("forged capability did not fail closed: %+v", status)
	}
	epoch := catalog.Epoch
	catalog.Epoch = ""
	result, err := worker.ExchangeDesktop(ctx, contract.DesktopExchange{Schema: contract.DesktopVersion, Epoch: epoch, Catalog: catalog})
	if err != nil || len(result.Directives) != 0 {
		t.Fatalf("forged capability reached the worker: %+v, %v", result, err)
	}
}

func TestMobileDesktopControlRejectsStaleTarget(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()

	session, worker, catalog := mobileDesktopFixture(t, ctx, true)
	targets, err := Targets(ctx, session)
	if err != nil || len(targets) != 1 || !targets[0].Input {
		t.Fatalf("unexpected control catalog: %+v, %v", targets, err)
	}

	stale := targets[0]
	stale.Target.Generation = remote.Hash("previous desktop generation")
	desktop, err := Start(ctx, session, stale, "control", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()

	status := awaitDesktopFixtureClosed(t, ctx, desktop)
	if status.Control || status.Message != "the desktop connection changed. Refresh the machine list and try again" {
		t.Fatalf("stale control selection did not ask for a refresh: %+v", status)
	}

	epoch := catalog.Epoch
	catalog.Epoch = ""
	result, err := worker.ExchangeDesktop(ctx, contract.DesktopExchange{Schema: contract.DesktopVersion, Epoch: epoch, Catalog: catalog})
	if err != nil || len(result.Directives) != 0 {
		t.Fatalf("stale control selection reached the worker: %+v, %v", result, err)
	}
}

func TestInputBatchExhaustionClosesControl(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := make(chan Input, desktopInputCapacity)
	desktop := &Viewer{
		cancel: cancel,
		status: Status{State: "running", Control: true},
		lease:  time.Now().Add(time.Minute),
		input:  queue,
	}
	move := Input{Kind: "move", X: 0.25, Y: 0.75}
	for range cap(queue) - 1 {
		queue <- move
	}

	if err := desktop.SendInput([]Input{move, move}); err == nil {
		t.Fatal("oversubscribed input batch was accepted")
	}
	if len(queue) != cap(queue)-1 || ctx.Err() == nil || desktop.Status().State != "closing" || desktop.Status().Control {
		t.Fatalf("queue exhaustion did not reject the whole batch and close promptly: %d, %+v", len(queue), desktop.Status())
	}
}

func TestQueuedInputRechecksScopeBeforeWriting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	queue := make(chan Input, desktopInputCapacity)
	locked := false
	desktop := &Viewer{
		status: Status{State: "running", Control: true},
		lease:  time.Now().Add(time.Minute), input: queue, cancel: cancel,
		checkInputScope: func() error {
			if locked {
				return remote.ErrOperatorLocked
			}
			return nil
		},
	}
	if err := desktop.SendInput([]Input{{Kind: "move"}}); err != nil {
		t.Fatal(err)
	}

	locked = true
	writer, reader := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	if err := writeDesktopRecords(ctx, writer, queue, desktop.inputDeadline); !errors.Is(err, remote.ErrOperatorLocked) {
		t.Fatalf("queued event did not stop at the scoped write check: %v", err)
	}
	if desktop.Status().Control || ctx.Err() == nil {
		t.Fatal("control channel stayed active after the scoped session locked")
	}
}

func TestInputRejectsExpiredLease(t *testing.T) {
	desktop := &Viewer{
		status: Status{State: "running", Control: true},
		lease:  time.Now().Add(-time.Second),
		input:  make(chan Input, desktopInputCapacity),
	}
	if desktop.SendInput([]Input{{Kind: "key", HIDUsage: 4, Down: true}}) == nil || desktop.ReleaseInput() == nil {
		t.Fatal("expired lease accepted input")
	}
	if _, err := desktop.inputDeadline(); err == nil {
		t.Fatal("expired lease allowed the writer to send queued input")
	}
}

func awaitDesktopFixtureFrame(t *testing.T, ctx context.Context, desktop *Viewer, workerResult <-chan error) Frame {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for desktop pixels: %+v", desktop.Status())
		case err := <-workerResult:
			t.Fatalf("worker exited before desktop streaming: %v", err)
		case <-ticker.C:
			if frame := desktop.FrameAfter(0); frame.Sequence != 0 {
				return frame
			}
			if desktop.Status().State == "closed" {
				t.Fatalf("desktop closed before streaming: %+v", desktop.Status())
			}
		}
	}
}

func awaitDesktopFixtureClosed(t *testing.T, ctx context.Context, desktop *Viewer) Status {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if status := desktop.Status(); status.State == "closed" {
			return status
		}
		select {
		case <-ctx.Done():
			t.Fatal("desktop did not finish closing")
		case <-ticker.C:
		}
	}
}

func mobileDesktopFixture(t *testing.T, ctx context.Context, allowControl bool) (*remote.Client, *remote.Client, contract.DesktopCatalog) {
	t.Helper()
	return desktopFixture(t, ctx, allowControl, "")
}

func desktopFixture(t *testing.T, ctx context.Context, allowControl bool, scopedState string, extraGrants ...contract.AccessGrant) (*remote.Client, *remote.Client, contract.DesktopCatalog) {
	t.Helper()
	brokerIdentity := testIdentity(t)
	phoneIdentity := testIdentity(t)
	workerIdentity := testIdentity(t)
	otherIdentity := testIdentity(t)
	phoneToken, workerToken, otherToken := testSecret(t), testSecret(t), testSecret(t)
	fingerprint := remoteidentity.Fingerprint(workerIdentity.PublicKey)
	otherFingerprint := remoteidentity.Fingerprint(otherIdentity.PublicKey)
	workerMember := contract.ConnectionMember{Node: "worker", Fingerprint: fingerprint}
	otherMember := contract.ConnectionMember{Node: "desktop-without-grant", Fingerprint: otherFingerprint}
	grants := []contract.AccessGrant{{Feature: "desktop.view"}}
	grants = append(grants, extraGrants...)
	if allowControl {
		grants = append(grants, contract.AccessGrant{Feature: "desktop.control"})
	}
	policy := contract.AccessPolicy{Name: "desktop-test", Rules: []contract.AccessRule{{
		Source: otherMember, Destination: workerMember, ClientKey: phoneIdentity.PublicKey,
		ClientTokenHash: remote.Hash(phoneToken), Grants: grants,
	}}}

	root := filepath.Join(t.TempDir(), "broker")
	if err := remote.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	state := remote.BrokerState{
		Schema: contract.Version, Identity: &brokerIdentity, AdminHash: remote.Hash(testSecret(t)),
		Nodes: map[string]remote.Enrollment{
			workerMember.Node: {MachineKey: workerIdentity.PublicKey, TokenHash: remote.Hash(workerToken)},
			otherMember.Node:  {MachineKey: otherIdentity.PublicKey, TokenHash: remote.Hash(otherToken)},
		},
		Jobs: map[string]contract.Job{}, AccessPolicy: &policy,
	}
	if err := remote.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	broker, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(broker)
	if scopedState == "" {
		server.StartTLS()
	} else {
		server.Start()
	}
	t.Cleanup(server.Close)
	t.Cleanup(broker.CloseDesktopRelays)

	session, err := remote.NewWorkerClient(contract.WorkerConfig{
		Endpoint: server.URL, Token: phoneToken, BrokerKey: brokerIdentity.PublicKey,
		MachineKey: phoneIdentity.PublicKey, MachinePrivateKey: phoneIdentity.PrivateKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	session.HTTP.Transport = server.Client().Transport.(*http.Transport).Clone()
	t.Cleanup(session.HTTP.CloseIdleConnections)
	var signed remote.ScopedSession
	if err := session.Call(ctx, remote.ScopedSignInPath, struct{}{}, &signed); err != nil {
		t.Fatal(err)
	}
	session.Token = signed.Token
	if scopedState != "" {
		if err := remote.WritePrivate(filepath.Join(scopedState, "scoped-operator.json"), map[string]any{
			"source": otherMember, "identity": phoneIdentity, "broker_key": brokerIdentity.PublicKey, "endpoint": server.URL, "token": phoneToken,
		}); err != nil {
			t.Fatal(err)
		}
		if err := remote.WritePrivate(filepath.Join(scopedState, "scoped-session.json"), signed); err != nil {
			t.Fatal(err)
		}
	}

	publish := func(member contract.ConnectionMember, identity remoteidentity.Identity, token string) (*remote.Client, contract.DesktopCatalog) {
		t.Helper()
		worker, err := remote.NewWorkerClient(contract.WorkerConfig{
			Endpoint: server.URL, Token: token, BrokerKey: brokerIdentity.PublicKey,
			Node: member.Node, MachineKey: identity.PublicKey, MachinePrivateKey: identity.PrivateKey,
		})
		if err != nil {
			t.Fatal(err)
		}
		worker.HTTP.Transport = server.Client().Transport.(*http.Transport).Clone()
		t.Cleanup(worker.HTTP.CloseIdleConnections)

		catalog := contract.DesktopCatalog{
			Schema: contract.DesktopVersion, View: true, Input: true,
			Target:   contract.FeatureTarget{Node: member.Node, Fingerprint: member.Fingerprint, Generation: remote.Hash("owner-policy")},
			Provider: contract.DesktopProvider{ID: "fixture", Version: "1", Artifact: remote.Hash("provider")},
		}
		exchange := contract.DesktopExchange{Schema: contract.DesktopVersion, Catalog: catalog}
		result, err := worker.ExchangeDesktop(ctx, exchange)
		if err != nil {
			t.Fatal(err)
		}
		exchange.Epoch = result.Epoch
		if _, err := worker.ExchangeDesktop(ctx, exchange); err != nil {
			t.Fatal(err)
		}
		catalog.Epoch = result.Epoch
		return worker, catalog
	}

	publish(otherMember, otherIdentity, otherToken)
	worker, catalog := publish(workerMember, workerIdentity, workerToken)
	return session, worker, catalog
}

func serveDesktopFixture(ctx context.Context, worker *remote.Client, catalog contract.DesktopCatalog, mode string, onChannel func(net.Conn), allowClose <-chan struct{}) error {
	identity, pin, err := newDesktopIdentity()
	if err != nil {
		return err
	}

	exchange := contract.DesktopExchange{Schema: contract.DesktopVersion, Epoch: catalog.Epoch, Catalog: catalog}
	exchange.Catalog.Epoch = ""
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()

	var reference contract.DesktopReference
	var relay *remote.DesktopRelay
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			result, err := worker.ExchangeDesktop(ctx, exchange)
			if err != nil {
				return err
			}
			if len(result.Directives) == 0 {
				continue
			}
			directive := result.Directives[0]
			if directive.Open.Mode != mode {
				return errors.New("mobile desktop opened with a different mode")
			}
			if directive.Close {
				if relay == nil || directive.Open.Reference() != reference {
					return errors.New("desktop close changed the original streaming reference")
				}
				if allowClose != nil {
					select {
					case <-allowClose:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				exchange.Reports = []contract.DesktopReport{{Reference: reference, State: "closed", Ack: 1}}
				_, err := worker.ExchangeDesktop(ctx, exchange)
				return err
			}
			if relay != nil || len(directive.Signals) == 0 {
				continue
			}
			reference = directive.Open.Reference()
			signal := directive.Signals[0]
			if signal.Type != "binding" || signal.Sequence != 1 || signal.Reference != reference {
				return errors.New("unexpected viewer endpoint binding")
			}
			exchange.Reports = []contract.DesktopReport{{
				Reference: reference, State: "opening", Ack: 1,
				Signals: []contract.DesktopSignal{{Reference: reference, Sequence: 1, Type: "binding", Fingerprint: pin}},
			}}
			if _, err := worker.ExchangeDesktop(ctx, exchange); err != nil {
				return err
			}
			ticket, err := worker.DesktopRelayTicket(ctx, contract.DesktopRelayRequest{
				Reference: reference, Role: "worker", LocalFingerprint: pin, PeerFingerprint: signal.Fingerprint,
			})
			if err != nil {
				return err
			}
			relay, err = worker.AttachDesktopRelay(ctx, ticket)
			if err != nil {
				return err
			}
			defer relay.Close()
			connection, err := startDesktopFixtureChannel(ctx, relay, reference, mode, identity, signal.Fingerprint)
			if err != nil {
				return err
			}
			if onChannel != nil {
				onChannel(connection)
			}
			exchange.Reports = []contract.DesktopReport{{Reference: reference, State: "running", Ack: 1}}
		}
	}
}

func startDesktopFixtureChannel(ctx context.Context, relay *remote.DesktopRelay, reference contract.DesktopReference,
	mode string, identity tls.Certificate, viewerPin string) (net.Conn, error) {
	transport := &desktopRelayStream{ctx: ctx, relay: relay}
	_ = transport.SetDeadline(time.Now().Add(5 * time.Second))
	connection := tls.Server(transport, &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert,
		Certificates: []tls.Certificate{identity}, NextProtos: []string{desktopChannelVersion, desktopLosslessALPN},
		VerifyConnection: func(state tls.ConnectionState) error {
			fingerprint := sha256.Sum256(state.PeerCertificates[0].Raw)
			if hex.EncodeToString(fingerprint[:]) != viewerPin || state.NegotiatedProtocol != desktopLosslessALPN {
				return errors.New("unexpected authenticated viewer or protocol")
			}
			return nil
		},
	})
	if err := connection.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	kind, payload, err := readDesktopEnvelope(connection, 1, contract.MaxDesktopParameters)
	hello := desktopHelloMessage{Schema: desktopChannelVersion, Role: "viewer", Mode: mode, Reference: reference}
	exactHello, _ := json.Marshal(hello)
	if err != nil || kind != desktopHello || !bytes.Equal(payload, exactHello) {
		return nil, errors.New("viewer HELLO changed its role, restriction or identity")
	}
	hello.Role = "worker"
	workerHello, _ := json.Marshal(hello)
	if err := writeDesktopEnvelope(connection, 1, desktopHello, workerHello); err != nil {
		return nil, err
	}
	for sequence := uint64(2); sequence <= 3; sequence++ {
		kind, payload, err := readDesktopEnvelope(connection, sequence, contract.MaxDesktopParameters)
		if err != nil || kind != desktopCapture || string(payload) != `{"codec":"bgra-zlib","quality":"low","frame_rate":15}` {
			return nil, errors.New("viewer capture profile did not match the native lossless contract")
		}
		if err := writeDesktopEnvelope(connection, sequence, desktopCapture, payload); err != nil {
			return nil, err
		}
	}

	pixels := bytes.Repeat([]byte{17, 111, 193, 255}, 4)
	if err := writeDesktopEnvelope(connection, 4, desktopVideo, desktopFixtureFrame(pixels)); err != nil {
		return nil, err
	}
	return connection, nil
}

func desktopFixtureFrame(pixels []byte) []byte {
	return desktopFixtureSizedFrame(pixels, 2, 2, 1)
}

func desktopFixtureSizedFrame(pixels []byte, width, height uint32, sequence uint64) []byte {
	var header [32]byte
	copy(header[:], "DNP\x01\x01\x01")
	binary.BigEndian.PutUint32(header[8:12], width)
	binary.BigEndian.PutUint32(header[12:16], height)
	binary.BigEndian.PutUint64(header[24:32], sequence)
	var output bytes.Buffer
	output.Write(header[:])
	encoder := zlib.NewWriter(&output)
	_, _ = encoder.Write(pixels)
	_ = encoder.Close()
	return output.Bytes()
}

func TestMobileDesktopLosslessRejectsExtraDataAndReplay(t *testing.T) {
	pixels := make([]byte, 16)
	valid := desktopFixtureFrame(pixels)
	oversize := desktopFixtureFrame(append(pixels, 23))
	tail := append(bytes.Clone(valid), 23)
	width := bytes.Clone(valid)
	binary.BigEndian.PutUint32(width[8:12], 962)
	checksum := bytes.Clone(valid)
	checksum[len(checksum)-1] ^= 1

	failureCases := []struct {
		name     string
		frame    []byte
		previous uint64
	}{
		{name: "replayed", frame: valid, previous: 1},
		{name: "oversized resolution", frame: width},
		{name: "extra uncompressed pixels", frame: oversize},
		{name: "trailing compressed byte", frame: tail},
		{name: "corrupt checksum", frame: checksum},
	}
	for _, failure := range failureCases {
		t.Run(failure.name, func(t *testing.T) {
			if _, err := decodeFrame(failure.frame, failure.previous); err == nil {
				t.Fatal("invalid frame was accepted")
			}
		})
	}
	if frame, err := decodeFrame(valid, 0); err != nil || frame.Sequence != 1 {
		t.Fatalf("valid frame rejected: %+v, %v", frame, err)
	}
}

func TestMobileDesktopRejectsDifferentWorkerCertificate(t *testing.T) {
	viewer, _, err := newDesktopIdentity()
	if err != nil {
		t.Fatal(err)
	}
	worker, pin, err := newDesktopIdentity()
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(worker.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	state := tls.ConnectionState{
		Version: tls.VersionTLS13, NegotiatedProtocol: desktopLosslessALPN,
		PeerCertificates: []*x509.Certificate{certificate},
	}
	config, err := desktopClientTLS(viewer, pin)
	if err != nil || config.VerifyConnection(state) != nil {
		t.Fatalf("verification rejected the bound worker: %v", err)
	}
	config, err = desktopClientTLS(viewer, remote.Hash("different worker"))
	if err != nil || config.VerifyConnection(state) == nil {
		t.Fatal("verification accepted a worker with a different fingerprint")
	}
}

func TestDesktopEnvelopeMaximumPayload(t *testing.T) {
	payload := make([]byte, desktopMaximumMedia+1)
	var wire bytes.Buffer
	if err := writeDesktopEnvelope(&wire, 1, desktopVideo, payload); err == nil || wire.Len() != 0 {
		t.Fatal("oversized desktop record reached the writer")
	}

	payload = payload[:desktopMaximumMedia]
	if err := writeDesktopEnvelope(&wire, 1, desktopVideo, payload); err != nil {
		t.Fatal(err)
	}
	kind, decoded, err := readDesktopEnvelope(&wire, 1, desktopMaximumMedia)
	if err != nil || kind != desktopVideo || !bytes.Equal(payload, decoded) {
		t.Fatalf("maximum desktop record did not round trip: kind %d, size %d, error %v", kind, len(decoded), err)
	}
}

func TestPinnedServerTrustValidatesCertificateUsageAndHostname(t *testing.T) {
	identity, _, err := newDesktopIdentity()
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	certificate.DNSNames = []string{"worker.example"}

	for _, tc := range []struct {
		name        string
		usage       x509.ExtKeyUsage
		hostname    string
		wantSuccess bool
	}{
		{"server identity", x509.ExtKeyUsageServerAuth, "worker.example", true},
		{"client-only identity", x509.ExtKeyUsageClientAuth, "worker.example", false},
		{"different host", x509.ExtKeyUsageServerAuth, "other.example", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			certificate.ExtKeyUsage = []x509.ExtKeyUsage{tc.usage}
			der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, certificate.PublicKey, identity.PrivateKey)
			if err != nil {
				t.Fatal(err)
			}
			leaf, err := x509.ParseCertificate(der)
			if err != nil {
				t.Fatal(err)
			}

			digest := sha256.Sum256(der)
			config, err := remoteidentity.PinnedServerTrust(hex.EncodeToString(digest[:]), tc.hostname, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = config.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}})
			if (err == nil) != tc.wantSuccess {
				t.Fatalf("pinned certificate verification: %v", err)
			}
		})
	}
}

func testIdentity(t *testing.T) remoteidentity.Identity {
	t.Helper()
	identity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func testSecret(t *testing.T) string {
	t.Helper()
	secret, err := remote.Secret()
	if err != nil {
		t.Fatal(err)
	}
	return secret
}
