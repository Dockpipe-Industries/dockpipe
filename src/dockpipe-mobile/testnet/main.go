// Command testnet serves a disposable mobile development network.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type options struct {
	origin          string
	certificate     string
	privateKey      string
	scratch         string
	listen          string
	pamProbe        string
	macOSProbe      string
	remoteViews     bool
	browserRenderer string
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--verify-pam-proof" {
		if verifyPAMProof(os.Args[2]) != nil {
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("testnet", flag.ContinueOnError)
	var config options
	flags.StringVar(&config.origin, "origin", "", "HTTPS origin the mobile client will use")
	flags.StringVar(&config.certificate, "cert", "", "PEM TLS certificate chain for that origin")
	flags.StringVar(&config.privateKey, "key", "", "PEM private key for the TLS certificate")
	flags.StringVar(&config.scratch, "scratch", "", "new directory for private test network state")
	flags.StringVar(&config.listen, "listen", "127.0.0.1:47831", "explicit TCP bind address")
	flags.StringVar(&config.pamProbe, "pam-probe", "", "absolute path to the optional native Linux PAM preview probe")
	flags.StringVar(&config.macOSProbe, "macos-probe", "", "absolute path to the optional macOS Authorization Services receipt probe")
	flags.BoolVar(&config.remoteViews, "remote-views", false, "start a disposable worker with sample resources and an app")
	flags.StringVar(&config.browserRenderer, "browser-renderer", "", "optional isolated Browser fixture renderer on IPv4 loopback")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || config.certificate == "" || config.privateKey == "" || config.scratch == "" || config.listen == "" {
		return errors.New("provide --origin, --cert, --key, and --scratch without positional arguments")
	}
	if config.browserRenderer != "" && (!config.remoteViews || !contract.ValidBrowserRenderer(config.browserRenderer)) {
		return errors.New("the Browser renderer fixture requires --remote-views and an exact IPv4 loopback port")
	}

	origin, err := url.Parse(config.origin)
	if err != nil || contract.Endpoint(config.origin) != nil || origin.Scheme != "https" ||
		origin.Hostname() == "" || strings.TrimSuffix(config.origin, "/") != "https://"+origin.Host {
		return errors.New("--origin must be an HTTPS origin without credentials, path, query, or fragment")
	}

	keyPair, err := tls.LoadX509KeyPair(config.certificate, config.privateKey)
	if err != nil {
		return errors.New("could not load the supplied TLS certificate and private key")
	}
	certificate, err := x509.ParseCertificate(keyPair.Certificate[0])
	if err != nil || certificate.VerifyHostname(origin.Hostname()) != nil {
		return errors.New("the supplied TLS certificate must cover the HTTPS origin hostname")
	}

	scratch, err := filepath.Abs(config.scratch)
	if err != nil {
		return fmt.Errorf("resolve scratch directory: %w", err)
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", config.listen)
	if err != nil {
		return fmt.Errorf("bind test network: %w", err)
	}
	defer listener.Close()

	if err := os.Mkdir(scratch, 0700); err != nil {
		return fmt.Errorf("create new private scratch directory: %w", err)
	}
	var resources *previewResources
	if config.remoteViews {
		resources, err = createPreviewResources(scratch)
		if err != nil {
			return fmt.Errorf("prepare the preview worker: %w", err)
		}
		defer resources.browser.close()
		resources.browser.renderer = config.browserRenderer
	}
	broker, invitation, err := createFixture(scratch, strings.TrimSuffix(config.origin, "/"), resources)
	if err != nil {
		return fmt.Errorf("initialize test network: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	invitation.TestCertificate = certificate.Raw
	if config.pamProbe != "" && config.macOSProbe != "" {
		return errors.New("use only one native approval probe")
	}

	var approval *previewApproval
	if config.pamProbe != "" {
		approval, err = configurePAMApproval(scratch, config.pamProbe, invitation)
	} else if config.macOSProbe != "" {
		approval, err = configureMacOSApproval(scratch, config.macOSProbe, invitation)
	}

	if err != nil {
		return err
	}

	if approval != nil {
		broker.SetMobileApprovalHandler(approval.handle)
		invitation.HostApprovalTest = true
		invitation.HostApprovalPlatform = approval.platform
	}
	inventory := inventoryOnly(broker)
	if resources != nil {
		inventory = previewResourceRoutes(broker, inventory)
	}
	handler, err := qrPairing(scratch, invitation, inventory)

	if err != nil {
		return fmt.Errorf("publish private invitation: %w", err)
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{keyPair},
		},
	}
	fmt.Printf("Test network listening on %s\nPrivate invitation: %s\n",
		listener.Addr(), filepath.Join(scratch, pairingName))
	if resources != nil {
		fmt.Printf("Preview Browser address: http://%s/\n", resources.browser.address())
	}

	if resources != nil {
		if err := resources.start(ctx, invitation.Endpoint, invitation.BrokerKey, certificate); err != nil {
			return err
		}
	}
	return serve(ctx, server, listener)
}

func createFixture(scratch, origin string, resources *previewResources) (*remote.Broker, network.Invitation, error) {
	brokerIdentity, err := remoteidentity.New()
	if err != nil {
		return nil, network.Invitation{}, err
	}
	phoneIdentity, err := remoteidentity.New()
	if err != nil {
		return nil, network.Invitation{}, err
	}
	phoneToken, err := remote.Secret()
	if err != nil {
		return nil, network.Invitation{}, err
	}
	adminToken, err := remote.Secret()
	if err != nil {
		return nil, network.Invitation{}, err
	}

	nodes := make(map[string]remote.Enrollment)
	members := make(map[string]contract.ConnectionMember)
	for _, name := range []string{"test-phone-source", "test-blue", "test-green", "test-visible", "test-private"} {
		identity, err := remoteidentity.New()
		if err != nil {
			return nil, network.Invitation{}, err
		}
		token, err := remote.Secret()
		if err != nil {
			return nil, network.Invitation{}, err
		}

		nodes[name] = remote.Enrollment{MachineKey: identity.PublicKey, TokenHash: remote.Hash(token)}
		members[name] = contract.ConnectionMember{Node: name, Fingerprint: remoteidentity.Fingerprint(identity.PublicKey)}
	}

	policy := contract.AccessPolicy{Name: "mobile-test"}
	bundle := remote.Hash("unavailable fixture bundle")
	for _, name := range []string{"test-blue", "test-visible"} {
		grants := []contract.AccessGrant{{Feature: "monitoring.system"}}
		if name == "test-blue" {
			// Scoped group visibility requires a bundle grant for a member.
			grants = append(grants, contract.AccessGrant{
				Feature: "workflows.run",
				Bundles: []string{bundle},
			})
		}
		policy.Rules = append(policy.Rules, contract.AccessRule{
			Source:          members["test-phone-source"],
			Destination:     members[name],
			ClientKey:       phoneIdentity.PublicKey,
			ClientTokenHash: remote.Hash(phoneToken),
			Grants:          grants,
		})
	}

	if resources != nil {
		fingerprint := remoteidentity.Fingerprint(resources.identity.PublicKey)
		nodes[previewWorkerName] = remote.Enrollment{
			MachineKey: resources.identity.PublicKey, TokenHash: remote.Hash(resources.token),
		}
		policy.Rules = append(policy.Rules, contract.AccessRule{
			Source:      members["test-phone-source"],
			Destination: contract.ConnectionMember{Node: previewWorkerName, Fingerprint: fingerprint},
			ClientKey:   phoneIdentity.PublicKey, ClientTokenHash: remote.Hash(phoneToken),
			Grants: []contract.AccessGrant{
				{Feature: "files.read", Roots: []string{"preview"}},
				{Feature: "git.read", Roots: []string{"preview"}},
				{Feature: "monitoring.system"},
				{Feature: "monitoring.containers"},
				{Feature: "browser.connect", Addresses: resources.browser.grants()},
				{Feature: "workflows.run", Profiles: []string{previewAppProfile, previewWorkflowProfile}},
			},
		})
	}

	sampleRun := contract.Job{
		Submission: contract.Submission{
			ID: "preview-workflow", Node: "test-blue", BundleHash: bundle,
			Target: contract.FeatureTarget{
				Node: "test-blue", Fingerprint: members["test-blue"].Fingerprint,
				Generation: remote.Hash("mobile test generation"),
			},
		},
		RequestedBy: phoneIdentity.PublicKey, RequestedWorkerFingerprint: members["test-blue"].Fingerprint,
		Status: "cancelled", CreatedAt: time.Now().UTC(),
	}
	otherRun := sampleRun
	otherRun.ID = "other-device-workflow"
	otherRun.RequestedBy = nodes["test-private"].MachineKey
	state := remote.BrokerState{
		Schema:       contract.Version,
		Identity:     &brokerIdentity,
		AdminHash:    remote.Hash(adminToken),
		Nodes:        nodes,
		Jobs:         map[string]contract.Job{sampleRun.ID: sampleRun, otherRun.ID: otherRun},
		AccessPolicy: &policy,
		Groups: map[string]contract.ConnectionGroup{
			"test-blue-green": {
				Name:    "test-blue-green",
				Members: []contract.ConnectionMember{members["test-blue"], members["test-green"]},
			},
		},
	}
	if err := remote.WritePrivate(filepath.Join(scratch, "broker.json"), state); err != nil {
		return nil, network.Invitation{}, err
	}
	broker, err := remote.NewBroker(scratch)
	if err != nil {
		return nil, network.Invitation{}, err
	}

	return broker, network.Invitation{
		Schema:    network.InvitationSchema,
		Endpoint:  origin,
		Token:     phoneToken,
		BrokerKey: brokerIdentity.PublicKey,
		Identity:  phoneIdentity,
	}, nil
}

func inventoryOnly(broker *remote.Broker) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/machine-challenge", remote.ScopedSignInPath, remote.ScopedStatusPath,
			remote.ScopedSignOutPath, "/v1/nodes", "/v1/group-list", "/v1/jobs",
			contract.MobileApprovalBeginPath, contract.MobileApprovalCompletePath:
			request.Body = http.MaxBytesReader(writer, request.Body, 1024)
			broker.ServeHTTP(writer, request)
		default:
			http.NotFound(writer, request)
		}
	})
}

func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	result := make(chan error, 1)
	go func() {
		result <- server.ServeTLS(listener, "", "")
	}()

	select {
	case err := <-result:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return fmt.Errorf("stop test network gracefully: %w", err)
		}
	}

	return nil
}
