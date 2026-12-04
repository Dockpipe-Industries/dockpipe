package remote

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// LocalWorkflowMonitor provisions a private broker and worker for an operator
// who has no external broker. Jobs still use normal signed broker requests.
type LocalWorkflowMonitor struct {
	Client     *Client
	Target     contract.FeatureTarget
	broker     *Broker
	close      func()
	workerDone <-chan struct{}
}

type localWorkflowGrants struct {
	workerDone <-chan struct{}
	client     string
	target     contract.FeatureTarget
	pending    map[string]localWorkflowGrant
}

type localWorkflowGrant struct {
	submission contract.Submission
	expiresAt  time.Time
}

type LocalBrowserNetwork struct {
	Renderer    string
	Destination string
}

type LocalWorkerFeatures struct {
	TempDirectory string
	Browser       *LocalBrowserNetwork
	Terminal      *LocalTerminal
}

func StartLocalWorkflowMonitor(ctx context.Context, features LocalWorkerFeatures, executable string, execute func(context.Context, contract.Profile, string, io.Writer) contract.Result) (*LocalWorkflowMonitor, error) {
	root, err := infrastructure.MakePrivateTempDirectory(features.TempDirectory, "dockpipe-workflow-monitor-")
	if err != nil {
		return nil, err
	}
	shutdownOwnsResources := false
	defer func() {
		if !shutdownOwnsResources {
			_ = os.RemoveAll(root)
		}
	}()

	browser, terminal := features.Browser, features.Terminal
	if terminal != nil {
		if err := terminal.validate(ctx); err != nil {
			return nil, err
		}
	}
	workerRoot := filepath.Join(root, "worker")
	var workerIdentity *remoteidentity.Identity
	var releaseTerminalState func()
	if terminal != nil && terminal.StateRoot != "" {
		state, release, err := openLocalTerminalState(*terminal)
		if err != nil {
			return nil, err
		}
		releaseTerminalState = sync.OnceFunc(release)
		defer func() {
			if !shutdownOwnsResources {
				releaseTerminalState()
			}
		}()
		workerRoot = state.workerRoot
		workerIdentity = &state.identity
	}

	broker, worker, caller, err := provisionLocalWorkflowBroker(root, features, workerIdentity)
	if err != nil {
		return nil, err
	}
	if browser != nil {
		if err := writeLocalBrowserNetwork(workerRoot, *browser); err != nil {
			return nil, err
		}
	}
	var terminalEnvironment, containerEnvironment []string
	if terminal != nil {
		if err := writeLocalTerminal(workerRoot, *terminal); err != nil {
			return nil, err
		}
		terminalEnvironment = terminal.Environment
		if len(terminal.Containers) != 0 {
			containerEnvironment = localTerminalDockerEnvironment()
		}
	}
	tlsConfig, roots, err := localWorkflowTLS()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: broker, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second}
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		_ = server.Serve(tls.NewListener(listener, tlsConfig))
	}()

	workerContext, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	var workerFailed bool
	worker.Endpoint = "https://" + listener.Addr().String()
	caller.Endpoint = worker.Endpoint
	go func() {
		defer close(workerDone)
		err := runWorker(workerContext, workerRoot, executable, worker, terminal != nil, nil,
			localWorkerOptions{execute: execute, roots: roots, terminalEnvironment: terminalEnvironment, containerEnvironment: containerEnvironment})
		if err != nil && (workerContext.Err() == nil || !errors.Is(err, workerContext.Err())) {
			workerFailed = true
			fmt.Fprintf(os.Stderr, "DockPipe workflow monitor stopped; inspect its private journal at %s\n", workerRoot)
		}
	}()

	networkDone := make(chan struct{})
	if browser == nil {
		close(networkDone)
	} else {
		go func() {
			defer close(networkDone)
			clearBrowserCatalog := func() {
				broker.mutex.Lock()
				delete(broker.networkState().catalogs, worker.Node)
				broker.mutex.Unlock()
			}
			err := runEmbeddedBrowserNetwork(workerContext, workerRoot, worker, roots, clearBrowserCatalog)
			if err != nil && workerContext.Err() == nil {
				fmt.Fprintf(os.Stderr, "DockPipe workflow browser networking stopped (%s).\n", networkServiceStopReason(err))
			}
		}()
	}

	closeMonitor := sync.OnceFunc(func() {
		stopWorker()
		<-workerDone
		<-networkDone
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		drainErr := server.Shutdown(shutdown)
		if drainErr != nil {
			_ = server.Close()
		}
		<-serverDone
		if releaseTerminalState != nil {
			releaseTerminalState()
		}
		if drainErr == nil && !workerFailed {
			_ = os.RemoveAll(root)
		}
	})
	shutdownOwnsResources = true

	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client, err := newLocalWorkflowClient(caller, roots)
	if err != nil {
		closeMonitor()
		return nil, err
	}
	var session ScopedSession
	err = client.Call(startup, ScopedSignInPath, struct{}{}, &session)
	if err != nil {
		client.HTTP.CloseIdleConnections()
		closeMonitor()
		return nil, err
	}
	client.Token = session.Token
	for startup.Err() == nil {
		broker.mutex.Lock()
		catalog, ready := broker.features.catalogs[worker.Node]
		if ready && catalog.WorkflowDelivery {
			broker.localWorkflowGrants = &localWorkflowGrants{
				workerDone: workerDone, client: caller.MachineKey, target: catalog.Target,
				pending: make(map[string]localWorkflowGrant),
			}
		}
		broker.mutex.Unlock()
		catalogsReady := ready && catalog.WorkflowDelivery && localBrowserReady(startup, client, browser) && localTerminalReady(startup, client, terminal)
		select {
		case <-workerDone:
			cancel()
		case <-serverDone:
			cancel()
		default:
			if catalogsReady && startup.Err() == nil {
				return &LocalWorkflowMonitor{Client: client, Target: catalog.Target, broker: broker, close: closeMonitor, workerDone: workerDone}, nil
			}
		}
		if !pause(startup, 20*time.Millisecond) {
			break
		}
	}
	client.HTTP.CloseIdleConnections()
	closeMonitor()
	return nil, errors.New("local worker did not publish its configured capability catalogs")
}

const localWorkflowWorkerNode = "local-workflow-worker"

func provisionLocalWorkflowBroker(root string, features LocalWorkerFeatures, workerIdentity *remoteidentity.Identity) (*Broker, contract.WorkerConfig, contract.WorkerConfig, error) {
	const callerNode = "local-mcp-caller"
	worker, err := newLocalWorkflowIdentity(localWorkflowWorkerNode, workerIdentity)
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	caller, err := newLocalWorkflowIdentity(callerNode, nil)
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	source, err := newLocalWorkflowIdentity(callerNode, nil)
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	owner, err := Secret()
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	// The worker advertises no installed profiles. This grant allows scoped
	// sign-in before the operator reviews the first workflow bundle.
	grants := []contract.AccessGrant{{Feature: "workflows.run", Profiles: []string{"no-installed-profile"}}}
	if browser := features.Browser; browser != nil {
		grants = append(grants, contract.AccessGrant{Feature: "browser.connect", Scope: "limit", Addresses: []string{browser.Renderer, browser.Destination}})
	}
	if terminal := features.Terminal; terminal != nil {
		if terminal.Profile != nil {
			grants = append(grants, contract.AccessGrant{Feature: "terminal.host", Roots: []string{localTerminalRootID}})
		}
		if terminal.RestrictedRuntime != "" {
			grants = append(grants, contract.AccessGrant{Feature: "terminal.restricted", Scope: "limit", Roots: []string{localTerminalRootID}})
		}
		if len(terminal.Containers) != 0 {
			grants = append(grants, contract.AccessGrant{Feature: "terminal.container", Scope: "limit", Containers: terminal.Containers})
		}
	}
	state := BrokerState{
		Schema: contract.Version, AdminHash: Hash(owner), Jobs: make(map[string]contract.Job),
		Nodes: map[string]Enrollment{
			localWorkflowWorkerNode: {TokenHash: Hash(worker.Token), MachineKey: worker.MachineKey},
			callerNode:              {TokenHash: Hash(source.Token), MachineKey: source.MachineKey},
		},
		AccessPolicy: &contract.AccessPolicy{Name: "local-mcp", Rules: []contract.AccessRule{{
			Source:      contract.ConnectionMember{Node: callerNode, Fingerprint: remoteidentity.Fingerprint(source.MachineKey)},
			Destination: contract.ConnectionMember{Node: localWorkflowWorkerNode, Fingerprint: remoteidentity.Fingerprint(worker.MachineKey)},
			ClientKey:   caller.MachineKey, ClientTokenHash: Hash(caller.Token),
			Grants: grants,
		}}},
	}
	if err := WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	broker, err := NewBroker(root)
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	worker.BrokerKey = broker.state.Identity.PublicKey
	worker.Features = features.Terminal != nil
	worker.Delivery = &contract.DeliveryPermission{TimeoutSeconds: 30}
	caller.BrokerKey = worker.BrokerKey
	return broker, worker, caller, nil
}

func newLocalWorkflowIdentity(node string, existing *remoteidentity.Identity) (contract.WorkerConfig, error) {
	var identity remoteidentity.Identity
	if existing == nil {
		var err error
		identity, err = remoteidentity.New()
		if err != nil {
			return contract.WorkerConfig{}, err
		}
	} else {
		identity = *existing
	}
	token, err := Secret()
	if err != nil {
		return contract.WorkerConfig{}, err
	}
	return contract.WorkerConfig{Schema: contract.Version, Node: node, Token: token,
		MachineKey: identity.PublicKey, MachinePrivateKey: identity.PrivateKey}, nil
}

// AuthorizeSubmission binds the operator's approval to a single exact delivery.
// A committed broker job becomes the record of that approval for future reads.
func (monitor *LocalWorkflowMonitor) AuthorizeSubmission(submission contract.Submission) error {
	if submission.Validate() != nil || submission.Target != monitor.Target || submission.Root != "" || submission.BundleHash == "" {
		return errors.New("invalid local workflow authorization")
	}
	monitor.broker.mutex.Lock()
	defer monitor.broker.mutex.Unlock()

	grants := monitor.broker.localWorkflowGrants
	job, _, err := monitor.broker.lookupJob(submission.ID)
	if err == nil {
		if job.RequestedBy != grants.client || job.Submission != submission {
			return errors.New("job ID already binds different work")
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	select {
	case <-monitor.workerDone:
		return errors.New("local workflow worker has stopped; inspect the private journal before restarting DockPipe")
	default:
	}
	now := time.Now()
	maps.DeleteFunc(grants.pending, func(_ string, grant localWorkflowGrant) bool { return !now.Before(grant.expiresAt) })
	if pending, exists := grants.pending[submission.ID]; exists {
		if pending.submission != submission {
			return errors.New("job ID already binds different pending work")
		}
		return nil
	}
	if len(grants.pending) >= contract.MaxJobs {
		return errors.New("local workflow approval capacity reached")
	}
	grants.pending[submission.ID] = localWorkflowGrant{submission: submission, expiresAt: now.Add(time.Minute)}
	return nil
}

func (b *Broker) localWorkflowAllows(client string, submission contract.Submission, fingerprint string) bool {
	grants := b.localWorkflowGrants
	if grants == nil || grants.client != client || grants.target != submission.Target || grants.target.Fingerprint != fingerprint {
		return false
	}
	// A retained job records its exact caller and submission, including after
	// worker exit. Only a pending grant can authorize new work.
	if job, _, err := b.lookupJob(submission.ID); err == nil {
		return job.RequestedBy == client && job.Submission == submission
	} else if !os.IsNotExist(err) {
		return false
	}
	select {
	case <-grants.workerDone:
		return false
	default:
	}
	grant, exists := grants.pending[submission.ID]
	return exists && grant.submission == submission && time.Now().Before(grant.expiresAt)
}

func (monitor *LocalWorkflowMonitor) Close() {
	monitor.Client.HTTP.CloseIdleConnections()
	monitor.close()
}

func runEmbeddedBrowserNetwork(ctx context.Context, root string, worker contract.WorkerConfig, roots *x509.CertPool, clearCatalog func()) error {
	defer clearCatalog()

	grant, err := LoadNetworkPermissions(root)
	if err != nil {
		return err
	}
	client, err := newLocalWorkflowClient(worker, roots)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	for ctx.Err() == nil {
		current, err := LoadNetworkPermissions(root)
		if err != nil || current != grant {
			return errNetworkGrantUnavailable
		}
		// Each transport restart has a new generation. Old stream tickets
		// lose their catalog and can never attach to the replacement.
		err = runNetworkWorkerWithFence(ctx, root, worker, client, nil, func(ctx context.Context) error {
			return ctx.Err()
		}, nil)
		clearCatalog()

		if !retryable(err) || !pause(ctx, time.Second) {
			return err
		}
	}
	return ctx.Err()
}
