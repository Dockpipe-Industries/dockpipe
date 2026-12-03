package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// LocalWorkflowMonitor provisions a private broker and worker for an operator
// who has no external broker. Jobs still use normal signed broker requests.
type LocalWorkflowMonitor struct {
	Client *Client
	Target contract.FeatureTarget
	broker *Broker
	close  func()
}

func StartLocalWorkflowMonitor(ctx context.Context, execute func(context.Context, contract.Profile, string, io.Writer) contract.Result) (*LocalWorkflowMonitor, error) {
	root, err := os.MkdirTemp("", "dockpipe-workflow-monitor-")
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			_ = os.RemoveAll(root)
		}
	}()

	broker, worker, caller, err := provisionLocalWorkflowBroker(root)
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
		_ = server.Serve(listener)
	}()

	workerContext, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	worker.Endpoint = "http://" + listener.Addr().String()
	caller.Endpoint = worker.Endpoint
	go func() {
		defer close(workerDone)
		_ = runWorker(workerContext, filepath.Join(root, "worker"), "", worker, false, nil, execute)
	}()

	closeMonitor := func() {
		stopWorker()
		<-workerDone
		_ = server.Close()
		<-serverDone
		_ = os.RemoveAll(root)
	}
	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client, err := NewWorkerClient(caller)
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
		broker.mutex.Unlock()
		if ready && catalog.WorkflowDelivery {
			started = true
			return &LocalWorkflowMonitor{Client: client, Target: catalog.Target, broker: broker, close: closeMonitor}, nil
		}
		if !pause(startup, 20*time.Millisecond) {
			break
		}
	}
	client.HTTP.CloseIdleConnections()
	closeMonitor()
	return nil, errors.New("local workflow worker did not publish its delivery catalog")
}

func provisionLocalWorkflowBroker(root string) (*Broker, contract.WorkerConfig, contract.WorkerConfig, error) {
	const workerNode = "local-workflow-worker"
	const callerNode = "local-mcp-caller"
	worker, err := newLocalWorkflowIdentity(workerNode)
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	caller, err := newLocalWorkflowIdentity(callerNode)
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	source, err := newLocalWorkflowIdentity(callerNode)
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	owner, err := Secret()
	if err != nil {
		return nil, contract.WorkerConfig{}, contract.WorkerConfig{}, err
	}
	state := BrokerState{
		Schema: contract.Version, AdminHash: Hash(owner), Jobs: make(map[string]contract.Job),
		Nodes: map[string]Enrollment{
			workerNode: {TokenHash: Hash(worker.Token), MachineKey: worker.MachineKey},
			callerNode: {TokenHash: Hash(source.Token), MachineKey: source.MachineKey},
		},
		AccessPolicy: &contract.AccessPolicy{Name: "local-mcp", Rules: []contract.AccessRule{{
			Source:      contract.ConnectionMember{Node: callerNode, Fingerprint: remoteidentity.Fingerprint(source.MachineKey)},
			Destination: contract.ConnectionMember{Node: workerNode, Fingerprint: remoteidentity.Fingerprint(worker.MachineKey)},
			ClientKey:   caller.MachineKey, ClientTokenHash: Hash(caller.Token),
			// The worker advertises no installed profiles. This initial grant
			// permits sign-in before the operator reviews the first bundle.
			Grants: []contract.AccessGrant{{Feature: "workflows.run", Profiles: []string{"no-installed-profile"}}},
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
	worker.Delivery = &contract.DeliveryPermission{TimeoutSeconds: 30}
	caller.BrokerKey = worker.BrokerKey
	return broker, worker, caller, nil
}

func newLocalWorkflowIdentity(node string) (contract.WorkerConfig, error) {
	identity, err := remoteidentity.New()
	if err != nil {
		return contract.WorkerConfig{}, err
	}
	token, err := Secret()
	if err != nil {
		return contract.WorkerConfig{}, err
	}
	return contract.WorkerConfig{Schema: contract.Version, Node: node, Token: token,
		MachineKey: identity.PublicKey, MachinePrivateKey: identity.PrivateKey}, nil
}

// AllowReviewedBundle is called after Dockpipe consumes the workflow approval.
// The normal broker admission and worker checks still enforce this exact digest.
func (monitor *LocalWorkflowMonitor) AllowReviewedBundle(digest string) error {
	monitor.broker.mutex.Lock()
	defer monitor.broker.mutex.Unlock()

	policy := *monitor.broker.state.AccessPolicy
	policy.Rules = slices.Clone(policy.Rules)
	policy.Rules[0].Grants = slices.Clone(policy.Rules[0].Grants)
	grant := &policy.Rules[0].Grants[0]
	if slices.Contains(grant.Bundles, digest) {
		return nil
	}
	grant.Bundles = append(slices.Clone(grant.Bundles), digest)
	if err := policy.Validate(); err != nil {
		return err
	}
	monitor.broker.installAccessPolicy(&policy)
	return monitor.broker.save()
}

func (monitor *LocalWorkflowMonitor) Close() {
	monitor.Client.HTTP.CloseIdleConnections()
	monitor.close()
}
