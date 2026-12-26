package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

var (
	errNetworkGrantUnavailable   = errors.New("independent worker TCP network permission is unavailable or changed")
	errNetworkSessionUnavailable = errors.New("worker OS lock or sleep evidence is unavailable or changed")
	errNetworkLockUnavailable    = errors.New("worker network lifetime lock is unavailable")
)

// RunNetworkWorker owns one independent TCP worker lifetime. The caller owns
// cancellation and any private readiness signaling; normal services pass nil.
func RunNetworkWorker(parent context.Context, root string, config contract.WorkerConfig, client *Client, ready func() error) error {
	platform, err := osauth.New()
	if err != nil {
		return err
	}
	return runNetworkWorkerWithPlatform(parent, root, config, client, ready, platform, networkTrustRefresh)
}

func runNetworkWorkerWithPlatform(parent context.Context, root string, config contract.WorkerConfig, client *Client, ready func() error, platform DesktopSessionSnapshot, trustRefreshInterval time.Duration) error {
	return runNetworkWorkerSession(parent, root, config, client, ready, nil, platform, trustRefreshInterval, false)
}

func runNetworkWorkerWithFence(parent context.Context, root string, config contract.WorkerConfig, client *Client, ready func() error, checkSession func(context.Context) error, platform DesktopSessionSnapshot) error {
	return runNetworkWorkerSession(parent, root, config, client, ready, checkSession, platform, networkTrustRefresh, false)
}

func runNetworkWorkerSession(parent context.Context,
	root string,
	config contract.WorkerConfig,
	client *Client,
	ready func() error,
	checkSession func(context.Context) error,
	platform DesktopSessionSnapshot,
	trustRefreshInterval time.Duration,
	supervised bool) error {
	if client == nil || client.Identity == nil {
		return errors.New("network worker requires paired machine identity")
	}
	unlock, err := lockNetworkWorker(root)
	if err != nil {
		return fmt.Errorf("%w: %w", errNetworkLockUnavailable, err)
	}
	defer unlock()
	frozen, err := LoadNetworkPermissions(root)
	if err != nil {
		return fmt.Errorf("%w: %w", errNetworkGrantUnavailable, err)
	}
	if frozen.Validate() != nil || !frozen.Enabled || (frozen.ShareTLSTrust && platform == nil) {
		return errNetworkGrantUnavailable
	}

	var login *networkLogin
	if checkSession == nil {
		login = &networkLogin{platform: platform}
		checkSession = NewDesktopSessionFence(login).Check
	}
	if ready != nil {
		ready = sync.OnceValue(ready)
	}

	session := networkSession{
		root:                 root,
		config:               config,
		client:               client,
		platform:             platform,
		checkSession:         checkSession,
		trustRefreshInterval: trustRefreshInterval,
		frozen:               frozen,
	}

	for {
		err = session.runGeneration(parent, ready)
		if supervised && transientNetworkDial(err) && parent.Err() == nil {
			session.delay = nextNetworkDelay(session.delay)
			fmt.Fprintf(os.Stderr, "Remote TCP network broker dial failed; checking for a fresh advertisement in %s.\n", session.delay)
			err = session.waitForRecovery(parent)
			if err == nil {
				continue
			}
		}

		if parent.Err() != nil {
			return parent.Err()
		}
		if login == nil || !errors.Is(err, errNetworkSessionUnavailable) {
			return err
		}
		if err := session.waitForLogin(parent, login); err != nil {
			return err
		}
		session.returned = true
	}
}

type networkSession struct {
	returned             bool
	delay                time.Duration
	root                 string
	config               contract.WorkerConfig
	client               *Client
	platform             DesktopSessionSnapshot
	checkSession         func(context.Context) error
	trustRefreshInterval time.Duration
	frozen               contract.NetworkPermissions
}

// runGeneration cancels and joins every stream before returning to the supervisor.
func (session *networkSession) runGeneration(parent context.Context,
	ready func() error) error {
	recovering := session.returned || session.delay > 0
	instance, err := Secret()
	if err != nil {
		return err
	}
	if err = session.checkSession(parent); err != nil {
		return fmt.Errorf("%w: %w", errNetworkSessionUnavailable, err)
	}
	target := contract.FeatureTarget{Node: session.config.Node, Fingerprint: remoteidentity.Fingerprint(session.config.MachineKey), Generation: Hash(instance)}
	material := collectNetworkTrust(parent, session.root, session.platform, target, session.frozen.ShareTLSTrust)
	if err := parent.Err(); err != nil {
		return err
	}
	if recovering && session.frozen.ShareTLSTrust && material.snapshot == nil {
		return errors.New("network trust unavailable during recovery")
	}

	permissionBytes, _ := json.Marshal(session.frozen)
	target.Generation = Hash(instance + string(permissionBytes) + material.summary.State + material.summary.Digest)
	catalog := contract.NetworkCatalog{
		Schema: contract.NetworkVersion, Enabled: true, Target: target, BrowserRenderer: session.frozen.BrowserRenderer,
	}
	if session.frozen.ShareTLSTrust {
		catalog.TLSTrust = &material.summary
		if material.snapshot != nil {
			if recovering {
				if err := session.verifyRecovery(parent); err != nil {
					return err
				}
			}

			material.snapshot.Target = target
			publication, stop := context.WithTimeout(parent, 5*time.Second)
			var accepted contract.NetworkTrustSummary
			err = session.client.Call(publication, "/v1/network-trust-publish", material.snapshot, &accepted)
			stop()
			if err != nil {
				return err
			}
			if accepted != material.summary {
				return errors.New("network trust publication changed its authenticated summary")
			}
		}
	}

	// Trust collection and publication can block. Check again before the
	// first catalog exchange, while the periodic monitors are not running.
	if recovering {
		if err := session.verifyRecovery(parent); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithCancelCause(parent)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel(nil)
	// Separate fence checks cancel a stalled exchange/dial rather than waiting
	// through its network timeout after a worker lock or grant change.
	if session.frozen.ShareTLSTrust {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ticker := time.NewTicker(session.trustRefreshInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					current := collectNetworkTrust(ctx, session.root, session.platform, target, true)
					if ctx.Err() != nil {
						return
					}
					if current.summary != material.summary {
						cancel(errNetworkTrustChanged)
						return
					}
				}
			}
		}()
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// The login fence survives broker reconnects. Let an in-flight
				// sample finish under its own deadline when this generation ends.
				if err := session.checkFences(parent); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	slots := make(chan struct{}, contract.MaxNetworkNodeStreams)
	announced := false
	for {
		var tickets []contract.NetworkTicket
		exchange, stop := context.WithTimeout(ctx, 3*time.Second)
		err = session.client.Call(exchange, "/v1/network-worker", catalog, &tickets)
		stop()
		if catalog.BrowserRenderer != "" && brokerRejectedCatalog(err) {
			catalog.BrowserRenderer = ""
			exchange, stop = context.WithTimeout(ctx, 3*time.Second)
			err = session.client.Call(exchange, "/v1/network-worker", catalog, &tickets)
			stop()
		}
		if err != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return err
		}
		if len(tickets) > contract.MaxNetworkNodeStreams {
			return errors.New("network directive capacity exceeded")
		}
		for _, ticket := range tickets {
			if ticket.Request.Validate() != nil || ticket.Request.Target != catalog.Target {
				return errors.New("network directive changed exact worker target")
			}
			select {
			case slots <- struct{}{}:
			default:
				return errors.New("network worker stream capacity exceeded")
			}
			workers.Add(1)
			go func(ticket contract.NetworkTicket) {
				defer workers.Done()
				defer func() { <-slots }()
				_ = session.client.ServeNetworkTCP(ctx, ticket, session.frozen)
			}(ticket)
		}
		if !announced {
			if ready != nil {
				if err = ready(); err != nil {
					return err
				}
			}
			session.returned = false
			session.delay = 0
			announced = true
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// The outer supervisor observes grant transitions after a lifetime stops.
// OS transitions stay inside the singleton. No destination open is replayed.
func runNetworkService(ctx context.Context, root string, start func(context.Context) error) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	previouslyEnabled := false
	var previous contract.NetworkPermissions
	for {
		if ctx.Err() != nil {
			return
		}
		permission, err := LoadNetworkPermissions(root)
		enabled := err == nil && permission.Enabled
		if enabled && (!previouslyEnabled || permission != previous) {
			previouslyEnabled = true
			previous = permission
			startErr := start(ctx)
			if errors.Is(startErr, errNetworkTrustChanged) {
				previouslyEnabled = false
			}
			if startErr != nil && !errors.Is(startErr, errNetworkTrustChanged) && ctx.Err() == nil {
				fmt.Fprintf(os.Stderr, "Remote TCP network service stopped (%s); verify the worker before re-enabling Network.\n",
					networkServiceStopReason(startErr))
			}
		} else if !enabled {
			previouslyEnabled = false
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func networkServiceStopReason(err error) string {
	var status *HTTPError
	switch {
	case errors.Is(err, errNetworkGrantUnavailable):
		return "grant-unavailable"
	case errors.Is(err, errNetworkSessionUnavailable):
		return "os-session-unavailable"
	case errors.Is(err, errNetworkLockUnavailable):
		return "worker-lock-unavailable"
	case errors.As(err, &status):
		return fmt.Sprintf("broker-http-%d", status.StatusCode)
	case retryable(err):
		return "broker-transport"
	default:
		return "worker-error"
	}
}
