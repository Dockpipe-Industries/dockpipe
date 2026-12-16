package remote

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func tunnelRecoveryFixture(t *testing.T) (*Broker, *Client, *EdgeSupervisor) {
	t.Helper()
	_, broker, admin, _ := testBroker(t)
	supervisor, _, _, _ := manualRecoveryFixture(t, "candidate")
	supervisor.public = func(context.Context, string) error {
		return errors.New("published edge returned HTTP 530 (error 1033)")
	}
	broker.edge = supervisor
	return broker, admin, supervisor
}

func previewTunnel(t *testing.T, admin *Client) contract.TunnelRecoveryPlan {
	t.Helper()
	var plan contract.TunnelRecoveryPlan
	if err := admin.Call(t.Context(), contract.TunnelPlanPath, struct{}{}, &plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestTunnelRecoveryApprovesOnlyLastExactPreviewAndNeverReplays(t *testing.T) {
	broker, admin, supervisor := tunnelRecoveryFixture(t)
	health := inspectTunnel(t, admin)
	if health.Public != "failed" || health.Connector != "failed" || !health.CanRecover || health.LiveWorkers != 0 {
		t.Fatal(health)
	}

	first := previewTunnel(t, admin)
	latest := previewTunnel(t, admin)
	if first.ID == latest.ID || !contract.ValidEdgeDigest(latest.ID) || !strings.Contains(latest.Summary, supervisor.journal.Request.CandidateSHA256) {
		t.Fatal(first, latest)
	}
	if len(supervisor.requests) != 0 || supervisor.journal.Result.Status != "failed" {
		t.Fatal("dry-run changed activation state")
	}

	var result contract.EdgeActivationStatus
	stale := contract.TunnelRecoveryApproval{ID: first.ID}
	if err := admin.Call(t.Context(), contract.TunnelRecoverPath, stale, &result); err == nil {
		t.Fatal("replaced preview was admitted")
	}

	approval := contract.TunnelRecoveryApproval{ID: latest.ID}
	if err := admin.Call(t.Context(), contract.TunnelRecoverPath, approval, &result); err != nil || result.ID != latest.ID || result.Status != "accepted" {
		t.Fatal(result, err)
	}
	if err := admin.Call(t.Context(), contract.TunnelRecoverPath, approval, &result); err == nil || len(supervisor.requests) != 1 {
		t.Fatal("approval was not consumed", err)
	}
	request := <-supervisor.requests
	if request.ID() != latest.ID || request.ManualRecovery == nil || request.Candidate.Executable != supervisor.imagePath(request.ManualRecovery.FailedActivationID, "candidate") {
		t.Fatal("supervisor received a different request")
	}

	// Exercise the admitted request through the real manual supervisor and
	// signed proof route. Only the child and local readiness are simulated.
	endpoint := httptest.NewTLSServer(broker)
	defer endpoint.Close()
	endpoint.Client().Timeout = 2 * time.Second
	key := broker.state.Identity.PublicKey
	supervisor.public = func(ctx context.Context, _ string) error {
		return probeEdgePublic(ctx, endpoint.URL, key, endpoint.Client())
	}
	clock := time.Now()
	supervisor.now = func() time.Time { return clock }
	supervisor.ready = func(context.Context, managedEdge, string) error {
		clock = clock.Add(time.Second)
		return nil
	}
	journal := supervisor.journal
	supervisor.activateManualRecovery(&journal)

	if journal.Result.Status != "healthy" || supervisor.lastVerified.IsZero() || journal.Result.ActiveSHA256 != request.CandidateSHA256 {
		t.Fatal(journal.Result)
	}
	defer supervisor.current.stop()

	recovered := inspectTunnel(t, admin)
	if recovered.Public != "verified" || recovered.Connector != "running" || recovered.CanRecover || recovered.Failure != "" {
		t.Fatal(recovered)
	}
}

func TestTunnelRecoveryRechecksAuthorityAtApproval(t *testing.T) {
	for _, mode := range []string{"job", "expired", "running", "different-cutover"} {
		t.Run(mode, func(t *testing.T) {
			broker, admin, supervisor := tunnelRecoveryFixture(t)
			plan := previewTunnel(t, admin)
			approval := contract.TunnelRecoveryApproval{ID: plan.ID}

			broker.mutex.Lock()
			switch mode {
			case "job":
				broker.state.Jobs["active"] = contract.Job{Status: "unknown"}
			case "expired":
				supervisor.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
			case "running":
				supervisor.current = newFixtureEdge(supervisor.journal.Request.CandidateSHA256)
			case "different-cutover":
				supervisor.journal.Result.ID = Hash("changed")
			}
			broker.mutex.Unlock()

			if err := admin.Call(t.Context(), contract.TunnelRecoverPath, approval, nil); err == nil || len(supervisor.requests) != 0 {
				t.Fatal("changed conditions allowed a launch", err)
			}
			if mode == "job" || mode == "running" {
				health := inspectTunnel(t, admin)
				if health.CanRecover || health.Public != "failed" {
					t.Fatal(health)
				}
			}
			broker.mutex.Lock()
			delete(broker.state.Jobs, "active")
			supervisor.current = nil
			supervisor.now = time.Now
			supervisor.journal.Result.ID = supervisor.journal.Request.ID()
			broker.mutex.Unlock()

			if err := admin.Call(t.Context(), contract.TunnelRecoverPath, approval, nil); err == nil {
				t.Fatal("consumed request was resubmitted after a failure")
			}
		})
	}
}
