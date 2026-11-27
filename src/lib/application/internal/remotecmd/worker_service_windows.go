//go:build windows

package remotecmd

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/process"
	remoteio "dockpipe/src/lib/infrastructure/remote"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

const bootWorkerServiceName = "DockpipeWorker"

type bootWorkerService struct {
	root   string
	report func(uint32, string)
}

func runBootWorkerService(root string) error {
	report := func(uint32, string) {}
	log, err := eventlog.Open(bootWorkerServiceName)
	if err == nil {
		defer log.Close()

		report = func(code uint32, message string) {
			_ = log.Error(code, message)
		}
	}

	return svc.Run(bootWorkerServiceName, bootWorkerService{root: root, report: report})
}

func (service bootWorkerService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	current := svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 5000}
	status <- current
	config, executable, err := service.prepare()
	if err != nil {
		service.report(2, err.Error())
		return true, 2
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- remoteio.RunWorkflowWorkerWithReadiness(ctx, service.root, executable, config, func() {
			close(ready)
		})
	}()

	var started <-chan struct{} = ready
	for {
		select {
		case <-started:
			started = nil
			current = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
			status <- current
		case err := <-done:
			if err != nil {
				service.report(3, "The Dockpipe workflow worker exited. Check its pairing, broker connectivity and private worker state.")
				return true, 3
			}
			return false, 0
		case request, open := <-requests:
			if !open || request.Cmd == svc.Stop || request.Cmd == svc.Shutdown {
				cancel()
				return service.awaitStop(done, status)
			}
			if request.Cmd == svc.Interrogate {
				status <- current
			}
		}
	}
}

func (service bootWorkerService) prepare() (contract.WorkerConfig, string, error) {
	var config contract.WorkerConfig
	if err := requireStandardWindowsServiceAccount(); err != nil {
		return config, "", err
	}
	if err := remoteio.ReadPrivate(filepath.Join(service.root, "worker.json"), &config); err != nil {
		return config, "", errors.New("The Windows service account must own a valid private Dockpipe pairing")
	}
	if err := remoteio.ValidateWorkerAuthority(config); err != nil {
		return config, "", errors.New("The Windows service account's Dockpipe pairing is invalid")
	}

	executable, err := process.Executable()
	if err != nil {
		return config, "", errors.New("The Windows service could not identify its Dockpipe executable")
	}

	return config, executable, nil
}

func requireStandardWindowsServiceAccount() error {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return errors.New("Could not verify the Windows service account")
	}
	if user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) ||
		user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) ||
		user.User.Sid.IsWellKnown(windows.WinNetworkServiceSid) {
		return errors.New("Run the Dockpipe Windows service under the standard account that owns its pairing")
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return errors.New("Could not verify the Windows service account's privileges")
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return errors.New("Could not verify the Windows service account's privileges")
	}

	// Service logons can report elevation even for a standard account. Check
	// the group SID itself, including deny-only SIDs on filtered admin tokens.
	for _, group := range groups.AllGroups() {
		if group.Sid.Equals(administrators) {
			return errors.New("Run the Dockpipe Windows service under a standard account without administrator privileges")
		}
	}

	return nil
}

func (service bootWorkerService) awaitStop(done <-chan error, status chan<- svc.Status) (bool, uint32) {
	current := svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: 5000}
	status <- current
	progress := time.NewTicker(2 * time.Second)
	defer progress.Stop()

	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()

	for {
		select {
		case <-done:
			return false, 0
		case <-deadline.C:
			service.report(4, "The Dockpipe worker exceeded its service stop deadline. Review any interrupted job before assigning new work.")
			return true, 4
		case <-progress.C:
			current.CheckPoint++
			status <- current
		}
	}
}
