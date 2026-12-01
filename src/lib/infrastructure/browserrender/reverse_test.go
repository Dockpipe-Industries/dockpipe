package browserrender

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func TestReverseDialRejectsDeniedDestination(t *testing.T) {
	const allowed = "app.internal:443"
	attempts := make(chan string, 2)
	dialer, _ := testReverseDialer(t, func(_ context.Context, address string) (net.Conn, error) {
		attempts <- address
		if address != allowed {
			return nil, errors.New("private authorization detail")
		}
		return testEchoConnection(), nil
	})

	if conn, err := dialer.Dial(t.Context(), "https://app.internal:443"); err == nil || conn != nil {
		t.Fatalf("malformed authority returned (%v, %v)", conn, err)
	}
	if conn, err := dialer.Dial(t.Context(), "127.0.0.1:443"); err == nil || conn != nil || err.Error() != "reverse TCP dial rejected with HTTP status 502" {
		t.Fatalf("denied authority returned (%v, %v)", conn, err)
	}
	assertReverseAttempt(t, attempts, "127.0.0.1:443")

	conn, err := dialer.Dial(t.Context(), allowed)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	assertReverseAttempt(t, attempts, allowed)
	if err := echoReversePayload(conn, []byte("authorized")); err != nil {
		t.Fatal(err)
	}
}

func assertReverseAttempt(t *testing.T, attempts <-chan string, expected string) {
	t.Helper()
	select {
	case attempt := <-attempts:
		if attempt != expected {
			t.Fatalf("authorization received %q, want %q", attempt, expected)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("authorization did not receive %q", expected)
	}
}

func TestReverseDialCarriesConcurrentFullDuplexStreams(t *testing.T) {
	dialer, _ := testReverseDialer(t, func(_ context.Context, _ string) (net.Conn, error) {
		return testEchoConnection(), nil
	})

	const count = 8
	start := make(chan struct{})
	results := make(chan error, count)
	for index := range count {
		go func() {
			<-start
			conn, err := dialer.Dial(t.Context(), "app.internal:8080")
			if err != nil {
				results <- err
				return
			}
			defer conn.Close()

			payload := bytes.Repeat([]byte{byte(index), 'x'}, 2*reverseWindow)
			results <- echoReversePayload(conn, payload)
		}()
	}
	close(start)

	for range count {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestReverseDialLimitsActiveStreams(t *testing.T) {
	dialer, _ := testReverseDialer(t, func(_ context.Context, _ string) (net.Conn, error) {
		return testEchoConnection(), nil
	})

	streams := make([]net.Conn, 0, reverseStreamLimit)
	defer func() {
		for _, stream := range streams {
			_ = stream.Close()
		}
	}()

	for range reverseStreamLimit {
		stream, err := dialer.Dial(t.Context(), "app.internal:443")
		if err != nil {
			t.Fatal(err)
		}
		streams = append(streams, stream)
	}
	if stream, err := dialer.Dial(t.Context(), "app.internal:443"); stream != nil || err == nil || err.Error() != "reverse TCP relay stream limit reached" {
		t.Fatalf("dial beyond the stream limit returned (%v, %v)", stream, err)
	}
}

func TestReverseStreamPreservesResponseAtUpstreamEOF(t *testing.T) {
	payload := bytes.Repeat([]byte("response"), reverseWindow)
	dialer, _ := testReverseDialer(t, func(_ context.Context, _ string) (net.Conn, error) {
		owner, peer := net.Pipe()
		go func() {
			defer peer.Close()
			_, _ = peer.Write(payload)
		}()
		return owner, nil
	})

	stream, err := dialer.Dial(t.Context(), "app.internal:443")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if err := stream.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	received, err := io.ReadAll(io.LimitReader(stream, int64(len(payload)+1)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("received %d response bytes, want %d", len(received), len(payload))
	}
}

func TestReverseStreamReportsInterruptedUpstream(t *testing.T) {
	dialer, _ := testReverseDialer(t, func(_ context.Context, address string) (net.Conn, error) {
		if address == "echo.internal:443" {
			return testEchoConnection(), nil
		}

		owner, peer := net.Pipe()
		go func() {
			defer peer.Close()
			_, _ = io.WriteString(peer, "partial response")
		}()
		return interruptedReverseUpstream{Conn: owner}, nil
	})

	stream, err := dialer.Dial(t.Context(), "app.internal:443")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if err := stream.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}

	received, err := io.ReadAll(stream)
	if string(received) != "partial response" || err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("interrupted upstream returned %q, %v", received, err)
	}

	// A stream reset must leave the authenticated session usable.
	echo, err := dialer.Dial(t.Context(), "echo.internal:443")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	if err := echoReversePayload(echo, []byte("after reset")); err != nil {
		t.Fatal(err)
	}
}

type interruptedReverseUpstream struct {
	net.Conn
}

func (upstream interruptedReverseUpstream) Read(payload []byte) (int, error) {
	read, err := upstream.Conn.Read(payload)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return read, err
}

func TestReverseDialCancelsPendingAuthorization(t *testing.T) {
	started := make(chan struct{})
	ended := make(chan struct{})
	dialer, _ := testReverseDialer(t, func(ctx context.Context, _ string) (net.Conn, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	result := make(chan error, 1)
	go func() {
		_, err := dialer.Dial(ctx, "app.internal:443")
		result <- err
	}()

	awaitReverseEvent(t, started)
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled dial returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceling the dial did not return")
	}
	awaitReverseEvent(t, ended)
}

func TestReverseStreamDeadlinesAndSessionLifetime(t *testing.T) {
	const address = "app.internal:443"
	peers := make(chan net.Conn, 1)
	closed := make(chan struct{})
	dialer, cancelServer := testReverseDialer(t, func(ctx context.Context, _ string) (net.Conn, error) {
		owner, peer := net.Pipe()
		peers <- peer
		context.AfterFunc(ctx, func() { close(closed) })
		return owner, nil
	})

	ctx, cancelDial := context.WithCancel(t.Context())
	defer cancelDial()
	conn, err := dialer.Dial(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cancelDial()
	peer := <-peers
	defer peer.Close()
	_ = peer.SetDeadline(time.Now().Add(3 * time.Second))

	input := make([]byte, 1)
	if err := conn.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(input); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expired read deadline returned %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write([]byte{'a'}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, input); err != nil || input[0] != 'a' {
		t.Fatalf("read after clearing the deadline returned (%q, %v)", input, err)
	}

	if err := conn.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{'b'}); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expired write deadline returned %v", err)
	}
	if err := conn.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{'c'}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(peer, input); err != nil || input[0] != 'c' {
		t.Fatalf("write after clearing the deadline returned (%q, %v)", input, err)
	}

	cancelServer()
	awaitReverseEvent(t, closed)
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if _, err := conn.Read(input); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("closed session left stream readable: %v", err)
	}
}

func testReverseDialer(t *testing.T, authorize func(context.Context, string) (net.Conn, error)) (*ReverseDialer, context.CancelFunc) {
	t.Helper()

	server, client := net.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- ServeReverseDials(ctx, reverseFrameBoundConn{server}, authorize) }()
	t.Cleanup(func() {
		cancel()
		_ = client.Close()
		select {
		case err := <-served:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("reverse session returned %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("reverse dial session did not stop")
		}
	})

	dialer, err := NewReverseDialer(reverseFrameBoundConn{client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dialer.Close() })
	return dialer, cancel
}

type reverseFrameBoundConn struct {
	net.Conn
}

func (conn reverseFrameBoundConn) Write(payload []byte) (int, error) {
	if len(payload) > reverseWindow {
		return 0, fmt.Errorf("%d-byte write exceeds signed relay frame size", len(payload))
	}
	return conn.Conn.Write(payload)
}

func testEchoConnection() net.Conn {
	owner, peer := net.Pipe()
	go func() {
		defer peer.Close()
		_, _ = io.Copy(peer, peer)
	}()
	return owner
}

func echoReversePayload(conn net.Conn, payload []byte) error {
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	writeResult := make(chan error, 1)
	go func() {
		_, err := conn.Write(payload)
		writeResult <- err
	}()

	received := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, received); err != nil {
		return err
	}
	if err := <-writeResult; err != nil {
		return err
	}
	if !bytes.Equal(received, payload) {
		return fmt.Errorf("reverse relay did not echo its %d-byte payload", len(payload))
	}
	return nil
}

func awaitReverseEvent(t *testing.T, event <-chan struct{}) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(3 * time.Second):
		t.Fatal("reverse stream lifecycle event did not arrive")
	}
}
