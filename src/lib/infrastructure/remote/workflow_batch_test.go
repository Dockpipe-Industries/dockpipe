package remote

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestWorkflowBatchAuditTokens(t *testing.T) {
	for input, want := range map[string]string{
		"":                      "",
		"worker-2_job":          "worker-2_job",
		Hash("batch"):           Hash("batch"),
		"a\r\nb\tc=d":           "invalid",
		"a\r\nb":                "a__b",
		"x\u2028y":              "invalid",
		strings.Repeat("a", 65): "invalid",
	} {
		if got := batchAuditToken(input); got != want {
			t.Errorf("audit token for %q = %q, want %q", input, got, want)
		}
	}
}

type batchFixture struct {
	broker                   *Broker
	owner, scheduler, worker *Client
	plan                     contract.WorkflowBatch
	submission               contract.BatchSubmission
}

func newBatchFixture(t *testing.T) batchFixture {
	t.Helper()

	broker, owner, worker, config, _, _, catalog := featureFixture(t)
	catalog.WorkflowDelivery = true
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	source := remoteidentityMustNew(t)
	broker.mutex.Lock()
	broker.state.Nodes["source"] = Enrollment{TokenHash: Hash("fixture-source"), MachineKey: source.PublicKey}
	broker.mutex.Unlock()

	key := remoteidentityMustNew(t)
	token, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	scheduler, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: owner.Endpoint, Token: token, BrokerKey: config.BrokerKey,
		MachineKey: key.PublicKey, MachinePrivateKey: key.PrivateKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(scheduler.HTTP.CloseIdleConnections)

	bundle := &contract.Bundle{
		WorkflowFile: "config.yml",
		Files:        []contract.BundleFile{{Path: "config.yml", Data: []byte("name: check\nvault: none\nsteps:\n  - kind: host\n    cmd: echo fixture\n")}},
	}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}

	rule := contract.AccessRule{
		Source:      contract.ConnectionMember{Node: "source", Fingerprint: remoteidentity.Fingerprint(source.PublicKey)},
		Destination: contract.ConnectionMember{Node: config.Node, Fingerprint: catalog.Target.Fingerprint},
		ClientKey:   key.PublicKey, ClientTokenHash: Hash(token),
		Grants: []contract.AccessGrant{{Feature: contract.BatchFeature, Bundles: []string{digest}, Roots: []string{"project"}}},
	}
	policy := contract.AccessPolicy{Name: "limited", Rules: []contract.AccessRule{rule}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	broker.installAccessPolicy(&policy)
	broker.mutex.Unlock()

	var session ScopedSession
	if err := scheduler.Call(t.Context(), ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	scheduler.Token = session.Token

	first := contract.Submission{ID: "first", Node: config.Node, Target: catalog.Target, Root: "project", BundleHash: digest}
	second := first
	second.ID = "second"
	return batchFixture{
		broker: broker, owner: owner, scheduler: scheduler, worker: worker,
		plan: contract.WorkflowBatch{
			ClientKey: key.PublicKey, ExpiresAt: time.Now().Add(time.Hour), PerWorker: 1,
			Jobs: []contract.Submission{first, second},
		},
		submission: contract.BatchSubmission{Request: contract.SubmitRequest{Submission: first, Bundle: bundle}},
	}
}

func (f *batchFixture) approve(t *testing.T) {
	t.Helper()
	var receipt map[string]string
	if err := f.owner.Call(t.Context(), contract.BatchApprovePath, f.plan, &receipt); err != nil {
		t.Fatal(err)
	}
	f.submission.BatchID = receipt["batch_id"]
}

func (f batchFixture) claim(t *testing.T) *contract.Job {
	t.Helper()
	var job *contract.Job
	if err := f.worker.Call(t.Context(), "/v1/next", map[string]string{"session": Hash("session")}, &job); err != nil {
		t.Fatal(err)
	}
	return job
}

func TestWorkflowBatchLockedAdmission(t *testing.T) {
	f := newBatchFixture(t)
	ctx := t.Context()
	platform := f.broker.security.platform.(*securityFixturePlatform)
	platform.authError = errors.New("authentication cancelled")
	if err := f.owner.Call(ctx, contract.BatchApprovePath, f.plan, nil); err == nil {
		t.Fatal("accepted stale authentication")
	}
	platform.authError = nil
	f.approve(t)
	original := f.submission.BatchID
	f.approve(t)
	if f.submission.BatchID != original {
		t.Fatal("approval retry replaced a live batch")
	}

	f.broker.security.Lock()

	for _, path := range []string{"/v1/submit", "/v1/jobs", "/v1/nodes", "/v1/terminal-open", contract.BatchApprovePath} {
		if err := f.scheduler.Call(ctx, path, f.submission.Request, nil); !errors.Is(err, errAccessDenied) {
			t.Fatalf("unexpected response for %s: %v", path, err)
		}
	}

	for _, change := range []func(*contract.BatchSubmission){
		func(s *contract.BatchSubmission) { s.BatchID = Hash("different") },
		func(s *contract.BatchSubmission) { s.Request.ID = "other" },
		func(s *contract.BatchSubmission) { s.Request.Target.Generation = Hash("stale") },
		func(s *contract.BatchSubmission) { s.Request.Root = "other" },
		func(s *contract.BatchSubmission) { s.Request.BindingGrant = Hash("secret") },
		func(s *contract.BatchSubmission) {
			s.Request.Bundle = &contract.Bundle{CLIArguments: []string{"version"}}
		},
	} {
		changed := f.submission
		change(&changed)
		if err := f.scheduler.Call(ctx, contract.BatchSubmitPath, changed, nil); err == nil {
			t.Fatal("accepted changed scope")
		}
	}
	if len(f.broker.state.Jobs) != 0 {
		t.Fatal("rejected requests mutated the queue")
	}

	replies := make(chan error, 3)
	for range cap(replies) {
		go func() {
			replies <- f.scheduler.Call(ctx, contract.BatchSubmitPath, f.submission, nil)
		}()
	}
	for range cap(replies) {
		if err := <-replies; err != nil {
			t.Fatal(err)
		}
	}

	if len(f.broker.state.Jobs) != 1 || !f.broker.security.Status().Locked {
		t.Fatal("duplicate submission or owner unlock")
	}
	f.broker.mutex.Lock()
	legacy, err := f.broker.nextWorkflow(f.submission.Request.Node, marshal(t, map[string]string{"session": Hash("legacy")}), false)
	f.broker.mutex.Unlock()
	if err != nil || legacy != nil {
		t.Fatal("legacy worker received a batch assignment")
	}

	job := f.claim(t)
	if job == nil || job.ID != "first" || job.BatchID != f.submission.BatchID {
		t.Fatal("missing batch assignment")
	}
	var receipt contract.Job
	if err := f.scheduler.Call(ctx, contract.BatchSubmitPath, f.submission, &receipt); err != nil ||
		receipt.Status != "running" || receipt.Session != "" || receipt.Result != nil {
		t.Fatalf("retry did not return a restricted running receipt: %v", err)
	}
}

func TestWorkflowBatchPendingBoundaries(t *testing.T) {
	for _, reason := range []string{"expiry", "restart", "revoke", "policy", "generation"} {
		t.Run(reason, func(t *testing.T) {
			f := newBatchFixture(t)
			f.approve(t)
			ctx := t.Context()
			for _, job := range f.plan.Jobs {
				submission := f.submission
				submission.Request.Submission = job
				if err := f.scheduler.Call(ctx, contract.BatchSubmitPath, submission, nil); err != nil {
					t.Fatal(err)
				}
			}

			switch reason {
			case "restart":
				reopened, err := NewBroker(filepath.Dir(f.broker.path))
				if err != nil {
					t.Fatal(err)
				}
				for _, job := range reopened.state.Jobs {
					if job.Status != "cancelled" {
						t.Fatal("restart retained pending authority")
					}
				}
				return
			case "expiry":
				f.broker.mutex.Lock()
				batch := f.broker.batches[f.plan.ClientKey]
				batch.deadline = time.Now().Add(-time.Second)
				f.broker.batches[f.plan.ClientKey] = batch
				f.broker.mutex.Unlock()
			case "policy":
				f.broker.mutex.Lock()
				f.broker.installAccessPolicy(nil)
				f.broker.mutex.Unlock()
			case "generation":
				target := f.plan.Jobs[0].Node
				f.broker.mutex.Lock()
				catalog := f.broker.features.catalogs[target]
				catalog.Target.Generation = Hash("replacement")
				f.broker.features.catalogs[target] = catalog
				f.broker.mutex.Unlock()
			case "revoke":
				running := f.claim(t)
				retry := f.claim(t)
				if running == nil || retry == nil || retry.ID != running.ID {
					t.Fatal("worker received concurrent assignments")
				}
				if err := f.owner.Call(ctx, contract.BatchRevokePath, map[string]string{"id": f.submission.BatchID}, nil); err != nil {
					t.Fatal(err)
				}
				cancelled, err := pollWorkflowCancellation(ctx, f.worker, running.ID, running.Session)
				if err != nil || cancelled {
					t.Fatal("revocation interrupted a running job")
				}
				result := map[string]any{"id": running.ID, "session": running.Session, "result": contract.Result{Status: "success"}}
				if err := f.worker.Call(ctx, "/v1/result", result, nil); err != nil {
					t.Fatal(err)
				}
			}

			if job := f.claim(t); job != nil {
				t.Fatal("worker received unauthorized assignment")
			}
			if reason != "generation" && f.scheduler.Call(ctx, contract.BatchSubmitPath, f.submission, nil) == nil {
				t.Fatal("expired authority still allowed submission")
			}
		})
	}
}

func TestWorkflowBatchClockBounds(t *testing.T) {
	now := time.Now()
	batch := workflowBatch{issued: now, deadline: now.Add(time.Hour)}
	if batch.current(now.Add(-time.Second)) || batch.current(batch.deadline) || !batch.current(now) {
		t.Fatal("invalid authorization interval")
	}
}
