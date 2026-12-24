package remote

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
)

func superviseNetworkWorker(ctx context.Context,
	root string,
	config contract.WorkerConfig,
	client *Client) error {
	platform, err := osauth.New()
	if err != nil {
		return err
	}

	fence := NewDesktopSessionFence(platform)
	return runNetworkWorkerSession(ctx, root, config, client, nil, fence.Check, platform, networkTrustRefresh, true)
}

// Only a failed dial proves that the broker could not have consumed the
// request. Never infer this from the diagnostic category or a general timeout.
func transientNetworkDial(err error) bool {
	transport, ok := err.(*url.Error)
	if !ok {
		// Client.call wraps HTTP.Do failures once. Machine challenges return them directly.
		transport, ok = errors.Unwrap(err).(*url.Error)
	}
	if !ok {
		return false
	}

	dial, ok := transport.Err.(*net.OpError)
	if !ok || dial.Op != "dial" {
		return false
	}

	cause := dial.Err
	if operation, ok := cause.(*os.SyscallError); ok {
		cause = operation.Err
	}

	switch failure := cause.(type) {
	case *net.DNSError:
		return !failure.IsNotFound && (failure.IsTimeout || failure.IsTemporary)
	case syscall.Errno:
		switch failure {
		case dialConnectionRefused, dialConnectionReset, dialTimedOut,
			dialNetworkUnreachable, dialHostUnreachable:
			return true
		}
	}

	return false
}

func nextNetworkDelay(previous time.Duration) time.Duration {
	if previous == 0 {
		return time.Second
	}

	return min(previous*2, 30*time.Second)
}

// Keep observing the original grant and OS session even during a long outage.
func (session *networkSession) waitForRecovery(ctx context.Context) error {
	deadline := time.Now().Add(session.delay)
	for {
		if !pause(ctx, min(time.Until(deadline), 250*time.Millisecond)) {
			return ctx.Err()
		}

		if err := session.checkFences(ctx); err != nil {
			return err
		}

		if !time.Now().Before(deadline) {
			return ctx.Err()
		}
	}
}

func (session *networkSession) checkFences(ctx context.Context) error {
	current, err := LoadNetworkPermissions(session.root)
	if err != nil || current != session.frozen {
		return errNetworkGrantUnavailable
	}
	if session.checkSession(ctx) != nil {
		return errNetworkSessionUnavailable
	}

	return ctx.Err()
}

func (session *networkSession) verifyRecovery(ctx context.Context) error {
	if err := verifyNetworkPairing(session.root, session.config, session.client); err != nil {
		return err
	}

	return session.checkFences(ctx)
}

// Verify the original pairing without adopting replacement credentials or
// changing the client shared by Terminal and the other worker services.
func verifyNetworkPairing(root string, original contract.WorkerConfig, client *Client) error {
	var current contract.WorkerConfig
	if err := ReadPrivate(filepath.Join(root, "worker.json"), &current); err != nil {
		return errors.New("network worker pairing unavailable")
	}

	original.BindingGrants = nil // Process-only grants are never persisted.
	if !reflect.DeepEqual(current, original) || ValidateWorkerAuthority(current) != nil ||
		client.Identity == nil || client.Identity.Validate() != nil || client.Identity.PublicKey != current.MachineKey ||
		client.BrokerKey != current.BrokerKey || client.Token != current.Token ||
		client.Endpoint != strings.TrimSuffix(current.Endpoint, "/") {
		return errors.New("network worker pairing or authority changed")
	}

	return nil
}
