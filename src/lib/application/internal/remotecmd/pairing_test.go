//go:build linux || darwin || windows

package remotecmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/hardwarekey"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/internal/testsupport/ossecurity"
	"dockpipe/src/lib/internal/testsupport/securitykey"
)

func TestOnlinePairingPersistsIdentityBeforeApproval(t *testing.T) {
	brokerRoot := filepath.Join(t.TempDir(), "broker")
	if err := remoteio.PrivateDirectory(brokerRoot); err != nil {
		t.Fatal(err)
	}
	operatorToken, err := remoteio.Secret()
	if err != nil {
		t.Fatal(err)
	}
	key := securitykey.New(t)
	registry, err := hardwarekey.NewRegistry(key.RootsPEM)
	if err != nil {
		t.Fatal(err)
	}
	options, session, err := registry.BeginRegistration()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.FinishRegistration(*session, key.Registration(encoded)); err != nil {
		t.Fatal(err)
	}
	brokerState := remoteio.BrokerState{
		Schema:      contract.Version,
		AdminHash:   remoteio.Hash(operatorToken),
		Nodes:       map[string]remoteio.Enrollment{},
		Jobs:        map[string]contract.Job{},
		PairingKeys: registry,
	}
	if err := remoteio.WritePrivate(filepath.Join(brokerRoot, "broker.json"), brokerState); err != nil {
		t.Fatal(err)
	}
	broker, err := remoteio.NewBroker(brokerRoot)
	if err != nil {
		t.Fatal(err)
	}
	securityDirectory, err := os.MkdirTemp("", "remote-os-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(securityDirectory)
	securityDirectory, err = filepath.EvalSymlinks(securityDirectory)
	if err != nil {
		t.Fatal(err)
	}
	securityDirectory = filepath.Join(securityDirectory, "private")
	if err := remoteio.PrivateDirectory(securityDirectory); err != nil {
		t.Fatal(err)
	}
	stopSecurity, err := broker.StartOperatorSecurity(context.Background(), ossecurity.Platform{Directory: securityDirectory})
	if err != nil {
		t.Fatal(err)
	}
	defer stopSecurity()
	authority := broker.OperatorAuthority()
	var initialized remoteio.BrokerState
	if err := remoteio.ReadPrivate(filepath.Join(brokerRoot, "broker.json"), &initialized); err != nil {
		t.Fatal(err)
	}
	brokerIdentity := initialized.Identity.PublicKey
	if err := authority.Unlock(context.Background(), os.Getpid()); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(t.TempDir(), "worker")
	var receivedPairingRequest atomic.Bool
	initialRequest := make(chan struct{})
	resumeInitialRequest := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/pairing-request" && receivedPairingRequest.CompareAndSwap(false, true) {
			close(initialRequest)
			select {
			case <-resumeInitialRequest:
			case <-r.Context().Done():
				return
			}
		}

		broker.ServeHTTP(w, r)
	}))
	defer server.Close()
	admin, err := remoteio.NewClient(server.URL, operatorToken)
	if err != nil {
		t.Fatal(err)
	}
	admin.OperatorProof = func(ctx context.Context, path string, body []byte) (remoteio.SecurityProof, error) {
		digest := sha256.Sum256(body)
		return authority.Sign(ctx, brokerIdentity, path, hex.EncodeToString(digest[:]))
	}
	defer admin.HTTP.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := admin.Call(ctx, "/v1/pairing-open", nil, nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	approvalRecorded := make(chan struct{})
	cliWorkdir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pair := func(root, node string, allowDelivery bool, timeout int) error {
		var delivery *contract.DeliveryPermission
		if allowDelivery {
			delivery = &contract.DeliveryPermission{TimeoutSeconds: timeout, CLIWorkdir: cliWorkdir}
		}
		return pairOnlineAwaitingApproval(ctx, root, server.URL, node, delivery, false,
			func(ctx context.Context) error {
				select {
				case <-approvalRecorded:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
	}
	finishApproval := func(code string) {
		t.Helper()
		approveTestPairing(t, ctx, admin, key, code)
		select {
		case approvalRecorded <- struct{}{}:
		case err := <-done:
			t.Fatalf("pairing ended before waiting for approval: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	go func() { done <- pair(root, "worker", true, 60) }()

	select {
	case <-initialRequest:
	case err := <-done:
		t.Fatalf("pairing ended before sending the first request: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	// The identity must already be on disk before the broker responds and pairing records its key.
	var saved contract.WorkerConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &saved); err != nil {
		t.Fatal(err)
	}
	close(resumeInitialRequest)

	var pending []contract.PairingStatus
	for len(pending) == 0 && ctx.Err() == nil {
		if err := admin.Call(ctx, "/v1/pairings", nil, &pending); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatal("request was not created")
	}
	finishApproval(pending[0].Code)
	if err := pair(root, "worker", true, 60); err != nil {
		t.Fatal(err)
	}
	var retried contract.WorkerConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &retried); err != nil {
		t.Fatal(err)
	}
	if retried.Token != saved.Token {
		t.Fatal("retry changed credential")
	}
	if retried.Delivery == nil || retried.Delivery.CLIWorkdir != cliWorkdir {
		t.Fatal("pairing lost the worker-selected CLI directory")
	}
	otherDirectory := &contract.DeliveryPermission{TimeoutSeconds: 60, CLIWorkdir: t.TempDir()}
	err = pairOnlineAwaitingApproval(ctx, root, server.URL, "worker", otherDirectory, false, func(context.Context) error {
		return errors.New("unexpected approval request")
	})
	if err == nil || !strings.Contains(err.Error(), "saved worker identity or authority differs") {
		t.Fatalf("pairing retry did not preserve the CLI working directory: %v", err)
	}
	if err := pair(root, "worker", true, 600); err == nil {
		t.Fatal("retry widened worker authority")
	}
	if err := pair(root, "other-worker", true, 60); err == nil {
		t.Fatal("retry changed worker identity")
	}
	if err := admin.Call(ctx, "/v1/revoke", map[string]string{"id": "worker"}, nil); err != nil {
		t.Fatal(err)
	}
	go func() { done <- pair(root, "worker", true, 60) }()
	pending = nil
	for len(pending) == 0 && ctx.Err() == nil {
		if err := admin.Call(ctx, "/v1/pairings", nil, &pending); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatal("fresh pairing request was not created")
	}
	var replacement contract.WorkerConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &replacement); err != nil {
		t.Fatal(err)
	}
	if replacement.Token == saved.Token {
		t.Fatal("revoked credential was reused")
	}
	finishApproval(pending[0].Code)

	clientRoot := filepath.Join(t.TempDir(), "client")
	go func() { done <- pair(clientRoot, "client", false, 60) }()
	pending = nil
	for len(pending) == 0 && ctx.Err() == nil {
		if err := admin.Call(ctx, "/v1/pairings", nil, &pending); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pending) != 1 || pending[0].Node != "client" {
		t.Fatalf("client-only pairing did not reach the broker: %+v", pending)
	}
	finishApproval(pending[0].Code)
	var clientPairing contract.WorkerConfig
	if err := remoteio.ReadPrivate(filepath.Join(clientRoot, "worker.json"), &clientPairing); err != nil {
		t.Fatal(err)
	}
	if clientPairing.Delivery != nil || clientPairing.Features || remoteio.ValidateWorkerAuthority(clientPairing) == nil {
		t.Fatal("client-only pairing enabled inbound execution")
	}
	if err := configureScopedOperator(clientRoot); err != nil {
		t.Fatal(err)
	}
	var scoped scopedOperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(clientRoot, "scoped-operator.json"), &scoped); err != nil {
		t.Fatal(err)
	}
	if scoped.Source.Node != clientPairing.Node || scoped.Identity.PublicKey == clientPairing.MachineKey || scoped.Token == clientPairing.Token {
		t.Fatal("scoped registration did not preserve independent roles")
	}
	if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &replacement); err != nil {
		t.Fatal(err)
	}
	t.Run("scoped CLI delivery", func(t *testing.T) {
		verifyScopedCLIDelivery(t, ctx, admin, replacement, clientRoot, scoped)
	})

	t.Run("local broker can also be a worker", func(t *testing.T) {
		go func() { done <- pair(brokerRoot, "local-worker", false, 60) }()
		pending = nil
		for len(pending) == 0 && ctx.Err() == nil {
			if err := admin.Call(ctx, "/v1/pairings", nil, &pending); err != nil {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if len(pending) != 1 || pending[0].Node != "local-worker" {
			t.Fatal("local worker request did not reach its broker")
		}
		finishApproval(pending[0].Code)

		var nodes []contract.NodeStatus
		if err := admin.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil {
			t.Fatal(err)
		}
		for _, node := range nodes {
			if node.Node == "local-worker" && node.Status == "paired" {
				if err := enablePairedWorker(ctx, brokerRoot, node); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("local worker missing after approval")
	})
}

func verifyScopedCLIDelivery(t *testing.T, ctx context.Context, admin *remoteio.Client, worker contract.WorkerConfig, clientRoot string, scoped scopedOperatorConfig) {
	t.Helper()

	workerClient, err := remoteio.NewWorkerClient(worker)
	if err != nil {
		t.Fatal(err)
	}
	defer workerClient.HTTP.CloseIdleConnections()
	target := contract.FeatureTarget{Node: worker.Node, Fingerprint: remoteidentity.Fingerprint(worker.MachineKey), Generation: strings.Repeat("a", 64)}
	catalog := contract.FeatureCatalog{
		Schema:           contract.FeatureVersion,
		Target:           target,
		WorkflowDelivery: true,
		Roots: []contract.FeatureRoot{
			{ID: "project", Name: "Project", FilesRead: true},
			{ID: "sibling", Name: "Sibling", FilesRead: true},
		},
	}
	if err := workerClient.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	workdir := t.TempDir()
	const workflow = "config.yml"
	if err := os.WriteFile(filepath.Join(workdir, workflow), []byte("name: example\nvault: none\nsteps:\n  - kind: host\n    cmd: echo fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle, err := remoteio.BuildBundle(workdir, workflow, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	apply := func(policy contract.AccessPolicy) {
		t.Helper()
		var preview struct {
			Digest   string                 `json:"digest"`
			Policy   contract.AccessPolicy  `json:"policy"`
			Previous *contract.AccessPolicy `json:"previous"`
		}
		request := map[string]any{"policy": policy}
		if err := admin.Call(ctx, "/v1/access-policy-preview", request, &preview); err != nil {
			t.Fatal(err)
		}
		request["expected_digest"] = preview.Digest
		if err := admin.Call(ctx, "/v1/access-policy-apply", request, nil); err != nil {
			t.Fatal(err)
		}
	}
	apply(contract.AccessPolicy{Name: "fleet", Rules: []contract.AccessRule{{
		Source:          scoped.Source,
		ClientKey:       scoped.Identity.PublicKey,
		ClientTokenHash: remoteio.Hash(scoped.Token),
		Destination:     contract.ConnectionMember{Node: target.Node, Fingerprint: target.Fingerprint},
		Grants:          []contract.AccessGrant{{Feature: "workflows.run", Roots: []string{"project"}, Bundles: []string{digest}}},
	}}})
	submit := func(id, root string) error {
		return Run([]string{"submit", "--state", clientRoot, "--node", target.Node, "--id", id, "--auth", "never",
			"--workdir", workdir, "--workflow-file", workflow, "--expected-digest", digest,
			"--expected-fingerprint", target.Fingerprint, "--expected-generation", target.Generation, "--expected-root", root}, nil)
	}
	if err := submit("unsigned", "project"); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("CLI was usable without a scoped sign-in: %v", err)
	}
	signInClient, err := scoped.client(scoped.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer signInClient.HTTP.CloseIdleConnections()
	var session remoteio.ScopedSession
	if err := signInClient.Call(ctx, remoteio.ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	if err := remoteio.WritePrivate(filepath.Join(clientRoot, scopedSessionFilename), session); err != nil {
		t.Fatal(err)
	}

	if err := submit("sibling", "sibling"); err == nil {
		t.Fatal("CLI reached an advertised folder outside its grant")
	}
	var jobs []contract.Job
	if err := admin.Call(ctx, "/v1/jobs", struct{}{}, &jobs); err != nil || len(jobs) != 0 {
		t.Fatalf("denied CLI work reached the queue: %d jobs, %v", len(jobs), err)
	}
	if err := submit("allowed", "project"); err != nil {
		t.Fatal(err)
	}
	var accepted contract.Job
	if err := admin.Call(ctx, "/v1/job", map[string]string{"id": "allowed"}, &accepted); err != nil ||
		accepted.Status != "queued" || accepted.Submission.Root != "project" || accepted.Node != target.Node {
		t.Fatalf("CLI submission lost its reviewed worker or folder: %+v, %v", accepted.Submission, err)
	}

	t.Run("dedicated batch client", func(t *testing.T) {
		grant := contract.AccessGrant{
			Feature: contract.BatchFeature,
			Roots:   []string{"project"},
			Bundles: []string{digest},
		}
		rule := contract.AccessRule{
			Source:          scoped.Source,
			ClientKey:       scoped.Identity.PublicKey,
			ClientTokenHash: remoteio.Hash(scoped.Token),
			Destination:     contract.ConnectionMember{Node: target.Node, Fingerprint: target.Fingerprint},
			Grants:          []contract.AccessGrant{grant},
		}
		apply(contract.AccessPolicy{Name: "fleet", Rules: []contract.AccessRule{rule}})

		entry := contract.Submission{
			ID: "approved", Node: target.Node, Target: target,
			Root: "project", BundleHash: digest,
		}
		plan := contract.WorkflowBatch{
			ClientKey: rule.ClientKey, ExpiresAt: time.Now().Add(time.Hour),
			PerWorker: 1, Jobs: []contract.Submission{entry},
		}
		path := filepath.Join(clientRoot, "batch.json")
		if err := remoteio.WritePrivate(path, plan); err != nil {
			t.Fatal(err)
		}
		if err := Run([]string{"batch-preview", "--state", clientRoot, "--request", path}, nil); err != nil {
			t.Fatal(err)
		}

		var receipt map[string]string
		if err := admin.Call(ctx, contract.BatchApprovePath, plan, &receipt); err != nil {
			t.Fatal(err)
		}
		if err := submit(entry.ID, entry.Root); err == nil {
			t.Fatal("ordinary submit accepted a batch-only client")
		}

		args := []string{
			"submit", "--state", clientRoot, "--auth", "never", "--batch", receipt["batch_id"],
			"--node", target.Node, "--id", entry.ID, "--workdir", workdir, "--workflow-file", workflow,
			"--expected-digest", digest, "--expected-root", entry.Root,
			"--expected-fingerprint", target.Fingerprint, "--expected-generation", target.Generation,
		}
		if err := Run(args, nil); err != nil {
			t.Fatal(err)
		}
	})

	apply(contract.AccessPolicy{Name: "fleet", Rules: []contract.AccessRule{}})
	if err := submit("revoked", "project"); err == nil {
		t.Fatal("CLI submitted work after the grant was removed")
	}
	var next *contract.Job
	if err := workerClient.Call(ctx, "/v1/next", map[string]string{"session": remoteio.Hash("test-worker-session")}, &next); err != nil || next != nil {
		t.Fatalf("worker received the job after revocation: %v, %v", next, err)
	}
}

func approveTestPairing(t *testing.T, ctx context.Context, admin *remoteio.Client, key *securitykey.Fixture, code string) {
	t.Helper()
	nonce, err := remoteio.Secret()
	if err != nil {
		t.Fatal(err)
	}
	var challenge contract.PairingChallenge
	if err := admin.Call(ctx, "/v1/approve-begin", contract.PairingChallengeRequest{Code: code, Nonce: nonce}, &challenge); err != nil {
		t.Fatal(err)
	}
	approval := contract.PairingApproval{
		Code:        code,
		ChallengeID: challenge.ID,
		Response:    key.Assertion(challenge.Options),
	}
	if err := admin.Call(ctx, "/v1/approve", approval, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryRejectsChangedPreviewBeforeContactingBroker(t *testing.T) {
	source := t.TempDir()
	workflow := filepath.Join(source, "work", "config.yml")
	if err := os.MkdirAll(filepath.Dir(workflow), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workflow, []byte("name: example\nsteps:\n  - id: run\n    kind: host\n    run: echo hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := submitDelivery(context.Background(), filepath.Join(t.TempDir(), "no-broker"), "worker", "job", source,
		"work/config.yml", nil, nil, nil, false, strings.Repeat("0", 64))
	if err == nil || !strings.Contains(err.Error(), "changed since preview") {
		t.Fatalf("unexpected result: %v", err)
	}
}
