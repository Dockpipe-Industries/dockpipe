//go:build windows

package remotecmd

import (
	"context"
	"time"

	remoteio "dockpipe/src/lib/infrastructure/remote"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

type bootBrokerService struct {
	run    func(context.Context, func()) error
	report func(string)
}

func runBootBrokerService(root string) error {
	report := func(string) {}
	log, err := eventlog.Open(remoteio.BrokerServiceName)
	if err == nil {
		defer log.Close()
		report = func(message string) { _ = log.Error(1, message) }
	}
	return svc.Run(remoteio.BrokerServiceName, bootBrokerService{
		report: report,
		run: func(ctx context.Context, ready func()) error {
			if err := requireStandardWindowsServiceAccount(); err != nil {
				return err
			}
			return serveWithReadiness(ctx, root, ready)
		},
	})
}

func (service bootBrokerService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	current := svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 10000}
	status <- current
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- service.run(ctx, func() { close(ready) })
	}()
	progress := time.NewTicker(3 * time.Second)
	defer progress.Stop()
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	var started <-chan struct{} = ready
	for {
		select {
		case <-started:
			started = nil
			deadline.Stop()
			current = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
			status <- current
		case <-progress.C:
			if current.State != svc.Running {
				current.CheckPoint++
				status <- current
			}
		case <-deadline.C:
			service.report("Broker service transition exceeded its deadline.")
			return true, 2
		case err := <-done:
			if ctx.Err() == nil || (err != nil && err != context.Canceled) {
				service.report("Broker exited unexpectedly. Check service account, private state, listener and connector.")
				return true, 1
			}
			return false, 0
		case request, open := <-requests:
			if request.Cmd == svc.Interrogate {
				status <- current
			}
			if !open || request.Cmd == svc.Stop || request.Cmd == svc.Shutdown {
				started = nil
				requests = nil
				cancel()
				current = svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: 10000}
				status <- current
				deadline.Reset(30 * time.Second)
			}
		}
	}
}
