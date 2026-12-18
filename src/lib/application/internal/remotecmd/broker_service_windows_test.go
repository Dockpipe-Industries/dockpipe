//go:build windows

package remotecmd

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
)

func TestBrokerServiceWaitsForReadinessAndHandlesShutdown(t *testing.T) {
	for _, command := range []svc.Cmd{svc.Stop, svc.Shutdown} {
		requests := make(chan svc.ChangeRequest, 1)
		statuses := make(chan svc.Status, 8)
		result := make(chan uint32, 1)
		ready := make(chan struct{})
		service := bootBrokerService{
			report: func(message string) { t.Error(message) },
			run: func(ctx context.Context, notify func()) error {
				<-ready
				notify()
				<-ctx.Done()
				return ctx.Err()
			},
		}
		go func() {
			_, code := service.Execute(nil, requests, statuses)
			result <- code
		}()
		expect := func(want svc.State) {
			t.Helper()
			select {
			case status := <-statuses:
				if status.State != want {
					t.Fatalf("got %v, want %v", status, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("missing service status")
			}
		}
		expect(svc.StartPending)
		close(ready)
		expect(svc.Running)
		requests <- svc.ChangeRequest{Cmd: command}
		expect(svc.StopPending)
		select {
		case code := <-result:
			if code != 0 {
				t.Fatalf("shutdown returned %d", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("shutdown timed out")
		}
	}
}
