package remotecmd

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

func serve(ctx context.Context, root string) error {
	return serveWithReadiness(ctx, root, func() {})
}

func serveWithReadiness(ctx context.Context, root string, ready func()) error {
	return serveBroker(ctx, root, ready, nil)
}

func serveBroker(ctx context.Context, root string, ready func(), desktop *remoteio.DesktopForwarding) error {
	if err := requireLocalBroker(root); err != nil {
		return err
	}
	if err := remoteio.PrivateDirectory(root); err != nil {
		return err
	}
	unlock, err := remoteio.Lock(filepath.Join(root, "broker.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	var config OperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "operator.json"), &config); err != nil {
		return err
	}
	if err := validateListen(config.Listen); err != nil {
		return err
	}

	// An existing login service can start without passing through setup or
	// installation. Check before opening our own listener so it cannot answer.
	var edge contract.EdgeConfig
	edgeErr := remoteio.ReadPrivate(filepath.Join(root, "edge.json"), &edge)
	hasEdge := edgeErr == nil
	if hasEdge {
		if err := validateEdge(edge); err != nil {
			return err
		}

		// Login can precede networking. Only a positive conflict should
		// prevent the existing supervisor from recovering an offline edge.
		if err := remoteio.CheckBrokerAddress(ctx, edge.Endpoint, ""); errors.Is(err, remoteio.ErrBrokerAlreadyRunning) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	} else if !os.IsNotExist(edgeErr) {
		return edgeErr
	}

	broker, err := remoteio.NewBroker(root)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := configureBrokerOIDC(ctx, root, broker); err != nil {
		return err
	}
	defer broker.CloseDesktopRelays()
	defer broker.CloseNetworkRelays()
	listener, err := net.Listen("tcp", config.Listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	platform, err := osauth.New()
	if err != nil {
		return err
	}
	closeSecurity, err := broker.StartOperatorSecurity(ctx, platform)
	if err != nil {
		return err
	}
	defer closeSecurity()

	if desktop != nil {
		if err := broker.OperatorAuthority().EnableDesktopForwarding(*desktop); err != nil {
			return err
		}
	}

	server := &http.Server{Handler: broker, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	defer server.Close()
	failures := make(chan error, 2)
	go func() { failures <- server.Serve(listener) }()

	var edgeFailures <-chan error
	if hasEdge {
		closeEdge, failures, err := broker.StartEdgeSupervisor(ctx, root, edge)
		if err != nil {
			return err
		}
		defer closeEdge()
		edgeFailures = failures
	}
	ready()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-edgeFailures:
		return err
	case err := <-failures:
		return err
	}
}
