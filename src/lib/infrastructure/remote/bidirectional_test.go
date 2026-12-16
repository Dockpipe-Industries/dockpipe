//go:build linux || darwin || windows

package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestBidirectionalClientsShareOneBrokerWithoutSharingAuthority(t *testing.T) {
	t.Parallel()

	broker, owner, _, _, _, _, _ := featureFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	provision := func(node string, run func(context.Context, string, string, contract.WorkerConfig) error) (*Client, contract.AccessRule, string, func()) {
		t.Helper()
		checkout := t.TempDir()
		executable := remoteTestExecutable(t, checkout, "success")
		workerIdentity := remoteidentityMustNew(t)
		workerToken, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		config := contract.WorkerConfig{
			Schema: contract.Version, Node: node, Endpoint: owner.Endpoint, Token: workerToken,
			BrokerKey: broker.state.Identity.PublicKey, MachineKey: workerIdentity.PublicKey,
			MachinePrivateKey: workerIdentity.PrivateKey,
			Profiles: map[string]contract.Profile{
				"bench": {Workdir: checkout, Workflow: "bench", TimeoutSeconds: 30, Artifacts: []string{"results/result.json"}},
			},
		}
		broker.mutex.Lock()
		broker.state.Nodes[node] = Enrollment{TokenHash: Hash(workerToken), MachineKey: workerIdentity.PublicKey}
		broker.mutex.Unlock()

		workerContext, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		state := filepath.Join(t.TempDir(), "worker")
		go func() { done <- run(workerContext, state, executable, config) }()
		stopWorker := sync.OnceFunc(func() {
			stop()
			select {
			case err := <-done:
				if err != nil && !errors.Is(err, context.Canceled) {
					t.Errorf("worker %s: %v", node, err)
				}
			case <-time.After(5 * time.Second):
				t.Errorf("worker %s did not stop", node)
			}
		})

		t.Cleanup(stopWorker)

		identity := remoteidentityMustNew(t)
		token, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		client, err := NewWorkerClient(contract.WorkerConfig{
			Endpoint: owner.Endpoint, Token: token, BrokerKey: config.BrokerKey,
			MachineKey: identity.PublicKey, MachinePrivateKey: identity.PrivateKey,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.HTTP.CloseIdleConnections)
		rule := contract.AccessRule{
			Source:    contract.ConnectionMember{Node: node, Fingerprint: remoteidentity.Fingerprint(workerIdentity.PublicKey)},
			ClientKey: identity.PublicKey, ClientTokenHash: Hash(token),
		}
		return client, rule, checkout, stopWorker
	}
	firstClient, firstRule, firstCheckout, stopFirst := provision("first", RunWorker)
	secondClient, secondRule, secondCheckout, _ := provision("second", RunWorkflowWorker)

	wait := func(ready func() bool) {
		t.Helper()
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		for !ready() {
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatal("bidirectional test did not reach the expected state")
			}
		}
	}
	wait(func() bool {
		broker.mutex.Lock()
		defer broker.mutex.Unlock()
		return broker.workerAllowsWorkflow(contract.Submission{Node: "first", Profile: "bench"}) &&
			broker.workerAllowsWorkflow(contract.Submission{Node: "second", Profile: "bench"})
	})

	work := []contract.AccessGrant{{Feature: "workflows.run", Profiles: []string{"bench"}}}
	firstRule.Destination, secondRule.Destination = secondRule.Source, firstRule.Source
	firstRule.Grants = work
	secondRule.Grants = []contract.AccessGrant{{Feature: "files.read", Roots: []string{"project"}}}
	apply := func() {
		t.Helper()
		change := accessPolicyChange{Policy: contract.AccessPolicy{Name: "fleet", Rules: []contract.AccessRule{firstRule, secondRule}}}
		preview := struct {
			Digest   string                 `json:"digest"`
			Policy   contract.AccessPolicy  `json:"policy"`
			Previous *contract.AccessPolicy `json:"previous"`
		}{}
		if err := owner.Call(ctx, "/v1/access-policy-preview", change, &preview); err != nil {
			t.Fatal(err)
		}
		change.ExpectedDigest = preview.Digest
		if err := owner.Call(ctx, "/v1/access-policy-apply", change, nil); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	for _, client := range []*Client{firstClient, secondClient} {
		var session ScopedSession
		if err := client.Call(ctx, ScopedSignInPath, struct{}{}, &session); err != nil {
			t.Fatal(err)
		}
		if !session.ExpiresAt.IsZero() {
			t.Fatal("broker attached a launcher timeout to a standalone scoped sign-in")
		}
		client.Token = session.Token
	}

	forward := contract.Submission{ID: "first-to-second", Node: "second", Profile: "bench"}
	reverse := contract.Submission{ID: "second-to-first", Node: "first", Profile: "bench"}
	if err := secondClient.Call(ctx, "/v1/submit", reverse, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("reverse workflow allowed before an independent grant: %v", err)
	}
	broker.mutex.Lock()
	_, wronglyQueued := broker.state.Jobs[reverse.ID]
	broker.mutex.Unlock()
	if wronglyQueued {
		t.Fatal("denied reverse workflow reached the queue")
	}
	if err := firstClient.Call(ctx, "/v1/submit", forward, nil); err != nil {
		t.Fatal(err)
	}
	secondRule.Grants = work
	apply()
	if err := secondClient.Call(ctx, "/v1/submit", reverse, nil); err != nil {
		t.Fatal(err)
	}
	for _, leg := range []struct {
		client   *Client
		other    *Client
		job      contract.Submission
		checkout string
	}{{firstClient, secondClient, forward, secondCheckout}, {secondClient, firstClient, reverse, firstCheckout}} {
		request := map[string]string{"id": leg.job.ID}
		var result contract.Job
		wait(func() bool {
			if err := leg.client.Call(ctx, "/v1/job", request, &result); err != nil {
				t.Fatal(err)
			}
			return result.Result != nil
		})
		if result.Node != leg.job.Node || result.Status != "success" ||
			string(result.Result.Artifacts["results/result.json"]) != `{"score":42}` {
			t.Fatalf("unexpected result on %s: %+v", leg.job.Node, result)
		}
		count, err := os.ReadFile(filepath.Join(leg.checkout, "count"))
		if err != nil || string(count) != "x" {
			t.Fatalf("worker %s did not execute exactly once: %q %v", leg.job.Node, count, err)
		}
		if err := leg.other.Call(ctx, "/v1/job", request, nil); !errors.Is(err, errAccessDenied) {
			t.Fatalf("other client could read %s: %v", leg.job.ID, err)
		}
	}

	// The remaining assertions concern the two signed-in clients. Join the
	// first worker so its next poll cannot race the deliberate revocation.
	stopFirst()
	if err := owner.Call(ctx, "/v1/revoke", map[string]string{"id": "first"}, nil); err != nil {
		t.Fatal(err)
	}
	// Simulate approval of the same enrolled identity without signing in again.
	broker.mutex.Lock()
	enrollment := broker.state.Nodes["first"]
	enrollment.Revoked = false
	broker.state.Nodes["first"] = enrollment
	broker.mutex.Unlock()
	if err := firstClient.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("reapproval revived a session closed by enrollment revocation")
	}
	if err := secondClient.Call(ctx, ScopedStatusPath, struct{}{}, nil); err != nil {
		t.Fatalf("revocation affected the other client's sign-in: %v", err)
	}
}
