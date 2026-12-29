package remote

import (
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func TestWorkflowAdmissionAcrossOperatorLock(t *testing.T) {
	for _, boundary := range []string{"idle", "absolute", "screen", "wake"} {
		t.Run(boundary, func(t *testing.T) {
			_, broker, owner, server := testBroker(t)
			token, _ := enroll(t, owner, "worker")
			worker, err := NewClient(server.URL, token)
			if err != nil {
				t.Fatal(err)
			}
			defer worker.HTTP.CloseIdleConnections()

			ctx := t.Context()
			submit := func(id string) error {
				request := contract.Submission{ID: id, Node: "worker", Profile: "bench"}
				return owner.Call(ctx, "/v1/submit", request, nil)
			}

			session := Hash("workflow-lock-session")
			claim := func(id string) {
				t.Helper()

				var job contract.Job
				if err := worker.Call(ctx, "/v1/next", map[string]string{"session": session}, &job); err != nil {
					t.Fatal(err)
				}

				if job.ID != id {
					t.Fatalf("claimed %q, want %q", job.ID, id)
				}
			}

			if err := submit("first"); err != nil {
				t.Fatal(err)
			}
			claim("first")

			if err := submit("second"); err != nil {
				t.Fatal(err)
			}

			authority := broker.security
			platform := authority.platform.(*securityFixturePlatform)
			platform.mutex.Lock()
			switch boundary {
			case "idle":
				platform.snapshot.Idle = 5 * time.Minute
			case "absolute":
				future := time.Now().Add(time.Hour + time.Second)
				authority.now = func() time.Time { return future }
			case "screen":
				platform.snapshot.Locked = true
			case "wake":
				platform.snapshot.SleepGeneration++
			}
			platform.mutex.Unlock()
			authority.Sample(ctx)

			if !authority.Status().Locked {
				t.Fatal("owner session remained unlocked")
			}

			if err := submit("third"); err == nil {
				t.Fatal("locked owner submitted new work")
			}

			cancelled, err := pollWorkflowCancellation(ctx, worker, "first", session)
			if err != nil || cancelled {
				t.Fatalf("worker heartbeat failed or requested cancellation: %v, %v", err, cancelled)
			}

			completion := map[string]any{
				"id":      "first",
				"session": session,
				"result":  contract.Result{Status: "success"},
			}
			if err := worker.Call(ctx, "/v1/result", completion, nil); err != nil {
				t.Fatal(err)
			}

			claim("second")
			if !authority.Status().Locked {
				t.Fatal("worker activity unlocked owner access")
			}
		})
	}
}
