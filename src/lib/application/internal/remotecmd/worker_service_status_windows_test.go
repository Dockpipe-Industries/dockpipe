//go:build windows

package remotecmd

import (
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

func TestInspectBootWorkerConfigMatchesOnlyItsPairing(t *testing.T) {
	const executable = `C:\Program Files\Dockpipe Worker\dockpipe.exe`
	const state = `C:\Users\Worker\AppData\Local\dockpipe\remote`
	const command = `"` + executable + `" remote worker-service --state "` + state + `"`
	const goodType = windows.SERVICE_WIN32_OWN_PROCESS
	const goodStartup = windows.SERVICE_AUTO_START

	tests := []struct {
		name        string
		root        string
		command     string
		serviceType uint32
		startType   uint32
		state       string
		wantError   bool
	}{
		{name: "same pairing", root: state, command: command, serviceType: goodType, startType: goodStartup, state: "current"},
		{name: "alternate casing", root: `c:\users\worker\appdata\local\Dockpipe\remote`, command: command, serviceType: goodType, startType: goodStartup, state: "current"},
		{name: "different pairing", root: `C:\Users\Operator\AppData\Local\dockpipe\remote`, command: command, serviceType: goodType, startType: goodStartup},
		{name: "manual startup still owns pairing", root: state, command: command, serviceType: goodType, startType: windows.SERVICE_DEMAND_START, state: "unavailable"},
		{name: "unexpected binary still owns pairing", root: state, command: `C:\scratch\dockpipe.exe remote worker-service --state "` + state + `"`, serviceType: goodType, startType: goodStartup, state: "unavailable"},
		{name: "unexpected service type still owns pairing", root: state, command: command, serviceType: windows.SERVICE_WIN32_SHARE_PROCESS, startType: goodStartup, state: "unavailable"},
		{name: "unknown registration fails closed", root: state, command: `"` + executable + `" remote worker`, wantError: true},
		{name: "expanded state fails closed", root: state, command: `"` + executable + `" remote worker-service --state "C:\Users\%USERNAME%\dockpipe\remote"`, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := mgr.Config{BinaryPathName: test.command, ServiceType: test.serviceType, StartType: test.startType}
			info, err := inspectBootWorkerConfig(config, executable, test.root)
			if test.wantError {
				if err == nil || info != nil {
					t.Fatalf("expected an unrecognized registration error, got %+v, %v", info, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if test.state == "" {
				if info != nil {
					t.Fatalf("unexpected service for another pairing: %+v", info)
				}
				return
			}
			if info == nil || info.State != test.state || info.Manager != "windows-service" {
				t.Fatalf("expected Windows service state %q, got %+v", test.state, info)
			}
		})
	}
}
