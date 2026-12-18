//go:build linux

package remote

import (
	"context"
	"errors"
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
		offline := true
		supervisor.public = func(context.Context, string) error {
			if offline {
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
			offline = want == "unavailable"
			time.Sleep(5 * time.Second)
			synctest.Wait()
			status, err := supervisor.status(request.ID())
			if err != nil || status.Status != want {
				t.Fatalf("want %s, got %s (%v)", want, status.Status, err)
			}
			if child != supervisor.current || !child.alive() {
				t.Fatal("network failure replaced the committed image")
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
