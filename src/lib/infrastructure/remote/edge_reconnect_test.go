//go:build linux

package remote

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestCommittedEdgeSurvivesOfflineBootAndNetworkLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		supervisor, request, _ := edgeActivationFixture(t)
		journal := supervisor.journal
		supervisor.activate(&journal)
		journal.Result.RecoveryUntil = time.Now().Add(-time.Second)
		if err := supervisor.publish(&journal, "healthy", "committed", request.CandidateSHA256); err != nil {
			t.Fatal(err)
		}
		supervisor.current.stop()
		var offline atomic.Bool
		offline.Store(true)
		supervisor.public = func(context.Context, string) error {
			if offline.Load() {
				return errors.New("offline")
			}
			return nil
		}
		if err := supervisor.boot(); err != nil {
			t.Fatal(err)
		}
		child := supervisor.current
		if child == nil || !child.alive() {
			t.Fatal("offline boot discarded the approved connector")
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		supervisor.ctx = ctx
		supervisor.watchInterval = time.Second
		go supervisor.run()
		for _, want := range []string{"unavailable", "healthy", "unavailable", "healthy"} {
			offline.Store(want == "unavailable")
			time.Sleep(5 * time.Second)
			synctest.Wait()
			status, err := supervisor.status(request.ID())
			if err != nil || status.Status != want {
				t.Fatalf("want %s, got %s (%v)", want, status.Status, err)
			}
			if child != supervisor.current || !child.alive() {
				t.Fatal("network failure replaced the committed image")
			}
			// A duplicate approval is a receipt for the completed operation.
			// Live connectivity is queried independently through edge-status.
			receipt, err := supervisor.accept(request, false)
			if err != nil || receipt.Status != "healthy" || receipt.ID != request.ID() {
				t.Fatalf("duplicate approval reported %q: %v", receipt.Status, err)
			}
			if len(supervisor.requests) != 0 {
				t.Fatal("duplicate approval queued a second activation")
			}
			observed, err := supervisor.status(request.ID())
			if err != nil || observed.Status != want {
				t.Fatalf("duplicate changed observed health to %q: %v", observed.Status, err)
			}
			var stored edgeActivationJournal
			if err := ReadPrivate(supervisor.journalPath(), &stored); err != nil || stored.Result.Status != "healthy" {
				t.Fatal("transient health changed durable approval", err)
			}
		}
		cancel()
		<-supervisor.done
	})
}
