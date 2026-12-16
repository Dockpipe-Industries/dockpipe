//go:build windows

package remotecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsInventoryIdentifiesLegacyAndQualificationState(t *testing.T) {
	const owner = "S-1-5-21-1-2-3-1001"
	fingerprint := strings.Repeat("a", 64)
	for _, fixture := range []struct {
		role string
		root string
		args []string
	}{
		{
			role: "broker",
			root: `C:\Dockpipe\Broker State`,
			args: []string{`C:\Dockpipe\dockpipe-worker.exe`, "--cli", `C:\Dockpipe\dockpipe.exe`, "--state", `C:\Dockpipe\Broker State`, "--role", "broker"},
		},
		{
			role: "worker",
			root: `C:\Old Install\Worker State`,
			args: []string{`C:\Old Install\dockpipe.exe`, "remote", "worker", "--state", `C:\Old Install\Worker State`},
		},
		{
			role: "worker",
			root: `D:\Qualification\State With Spaces`,
			args: []string{`C:\Dockpipe\dockpipe-worker.exe`, "--cli", `C:\Dockpipe\dockpipe.exe`, "--state", `D:\Qualification\State With Spaces`},
		},
	} {
		t.Run(fixture.root, func(t *testing.T) {
			name := remoteServiceName(fixture.root, fixture.role)
			xml, err := buildWindowsServiceTask(owner, name, fixture.args, fingerprint)
			if err != nil {
				t.Fatal(err)
			}

			actual, err := windowsTaskSemantics(strings.Replace(xml, "<Settings>", "<Settings><Enabled>false</Enabled>", 1))
			if err == nil {
				// The duplicate Enabled setting must keep the task ineligible.
				if _, _, err := managedWindowsTaskRegistration(name, owner, actual); err == nil {
					t.Fatal("duplicate enablement setting was accepted")
				}
			}

			actual, err = windowsTaskSemantics(disabledWindowsTaskXML(xml))
			if err != nil {
				t.Fatal(err)
			}
			role, root, err := managedWindowsTaskRegistration(name, owner, actual)
			if err != nil || role != fixture.role || root != fixture.root {
				t.Fatalf("found role=%q root=%q err=%v", role, root, err)
			}
			if _, _, err := managedWindowsTaskRegistration(name, "another-owner", actual); err == nil {
				t.Fatal("another account could manage the task")
			}
			if _, _, err := managedWindowsTaskRegistration(remoteServiceName(root, "unrelated"), owner, actual); err == nil {
				t.Fatal("a mismatched task name was accepted")
			}
		})
	}
}

func disabledWindowsTaskXML(xml string) string {
	return strings.Replace(xml, "    <AllowStartOnDemand>true</AllowStartOnDemand>\n    <Enabled>true</Enabled>",
		"    <AllowStartOnDemand>true</AllowStartOnDemand>\n    <Enabled>false</Enabled>", 1)
}

func TestWindowsServiceTaskPreservesDisabledAndRemovedRegistrations(t *testing.T) {
	owner, err := windowsServiceTaskOwner()
	if err != nil {
		t.Fatal(err)
	}
	root := `C:\Dockpipe\Worker State`
	name := remoteServiceName(root, "worker")
	args := []string{`C:\Dockpipe\dockpipe-worker.exe`, "--cli", `C:\Dockpipe\dockpipe.exe`, "--state", root}
	expected, err := buildWindowsServiceTask(owner, name, args, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	disabled := disabledWindowsTaskXML(expected)
	for _, fixture := range []struct {
		name    string
		current windowsTaskResponse
		change  windowsTaskChange
		want    []string
		wantErr string
	}{
		{
			name:    "automatic leaves disabled alone",
			current: windowsTaskResponse{Exists: true, Disabled: true, XML: disabled},
			change: windowsTaskChange{replace: true, pending: true, automaticMarkPending: func() error {
				t.Error("disabled task was marked pending")
				return nil
			}},
			want: []string{"read"},
		},
		{
			name: "automatic leaves uninstalled alone",
			change: windowsTaskChange{replace: true, automaticMarkPending: func() error {
				t.Error("missing task was marked pending")
				return nil
			}},
			want: []string{"read"},
		},
		{
			name:    "ordinary replacement reports disabled",
			current: windowsTaskResponse{Exists: true, Disabled: true, XML: disabled},
			change:  windowsTaskChange{replace: true},
			want:    []string{"read"},
			wantErr: "Enable service",
		},
		{
			name:    "explicit enable starts the reviewed task",
			current: windowsTaskResponse{Exists: true, Disabled: true, XML: disabled},
			change:  windowsTaskChange{enable: true},
			want:    []string{"read", "enable", "start"},
		},
		{
			name:    "explicit enable can refresh stale managed registration",
			current: windowsTaskResponse{Exists: true, Disabled: true, XML: strings.Replace(disabled, strings.Repeat("a", 64), strings.Repeat("b", 64), 1)},
			change:  windowsTaskChange{enable: true},
			want:    []string{"read", "register", "start"},
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var operations []string
			readback := strings.Replace(expected, "<Settings>", "<Settings>\n    ", 1)
			if readback == expected {
				t.Fatal("fixture did not vary the scheduler XML")
			}
			schedule := func(_ context.Context, request windowsTaskRequest) (windowsTaskResponse, error) {
				operations = append(operations, request.Action)
				switch request.Action {
				case "read":
					return fixture.current, nil
				case "enable":
					if request.Current != fixture.current.XML {
						t.Error("enable did not require the reviewed XML")
					}
				case "register":
					if !request.Enable || request.Current != fixture.current.XML {
						t.Error("replacement lacked explicit enablement or reviewed XML")
					}
				case "start":
					if request.Current != readback {
						t.Error("start did not require the reviewed XML")
					}
				default:
					t.Fatalf("unexpected request: %+v", request)
				}
				return windowsTaskResponse{Exists: true, XML: readback}, nil
			}

			err := changeWindowsServiceTask(context.Background(), name, expected, fixture.change, schedule)
			if fixture.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if fixture.wantErr != "" && (err == nil || !strings.Contains(err.Error(), fixture.wantErr)) {
				t.Fatalf("got %v, want error containing %q", err, fixture.wantErr)
			}
			if !slices.Equal(operations, fixture.want) {
				t.Fatalf("operations = %v, want %v", operations, fixture.want)
			}
		})
	}
}

func TestWindowsExplicitEnableReconcilesPendingUpdate(t *testing.T) {
	owner, err := windowsServiceTaskOwner()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	name := remoteServiceName(root, "worker")
	args := []string{filepath.Join(root, "dockpipe-worker.exe"), "--cli", filepath.Join(root, "dockpipe.exe"), "--state", root}
	expected, err := buildWindowsServiceTask(owner, name, args, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "worker-service-update.json")
	if err := os.WriteFile(marker, []byte("{\"pending\":true}"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, fail := range []bool{true, false} {
		enabled := false
		schedule := func(_ context.Context, request windowsTaskRequest) (windowsTaskResponse, error) {
			switch request.Action {
			case "read":
				if enabled {
					return windowsTaskResponse{Exists: true, Active: true, Instance: "fresh", XML: expected}, nil
				}
				return windowsTaskResponse{Exists: true, Disabled: true, XML: disabledWindowsTaskXML(expected)}, nil
			case "enable":
				enabled = true
			case "start":
				if fail {
					return windowsTaskResponse{}, errors.New("start failure")
				}
			case "disable-idle":
				if request.Current != expected {
					t.Fatal("rollback did not guard XML")
				}
				enabled = false
			default:
				t.Fatal(request.Action)
			}
			return windowsTaskResponse{Exists: true, XML: expected}, nil
		}

		err := changeWindowsServiceTask(context.Background(), name, expected, windowsTaskChange{enable: true, pendingPath: marker}, schedule)
		_, markerErr := os.Stat(marker)
		if fail && (err == nil || enabled || markerErr != nil) {
			t.Fatal("failed start did not preserve retry state")
		}
		if !fail && (err != nil || !enabled || !os.IsNotExist(markerErr)) {
			t.Fatalf("fresh verified activation did not finish: %v", err)
		}
	}
}

func TestWindowsInventoryTaskHealth(t *testing.T) {
	for _, fixture := range []struct {
		name string
		task windowsTaskObservation
		want string
	}{
		{"disabled before failure history", windowsTaskObservation{Disabled: true, State: windowsTaskReady, RecentResults: []uint32{1, 1}}, "disabled"},
		{"running after failures", windowsTaskObservation{State: windowsTaskRunning, RecentResults: []uint32{1, 1}}, "running"},
		{"recreated after failures", windowsTaskObservation{State: windowsTaskReady, LastResult: uint32(windows.SCHED_S_TASK_HAS_NOT_RUN), RecentResults: []uint32{1, 1}}, "stopped"},
		{"never run", windowsTaskObservation{State: windowsTaskReady, LastResult: uint32(windows.SCHED_S_TASK_HAS_NOT_RUN)}, "stopped"},
		{"stopped manually", windowsTaskObservation{State: windowsTaskReady, LastResult: uint32(windows.SCHED_S_TASK_TERMINATED)}, "stopped"},
		{"single failure", windowsTaskObservation{State: windowsTaskReady, LastResult: 1, RecentResults: []uint32{1, 0}}, "failed"},
		{"failed without history", windowsTaskObservation{State: windowsTaskReady, LastResult: 1}, "failed"},
		{"retry loop queued", windowsTaskObservation{State: windowsTaskQueued, LastResult: 1, RecentResults: []uint32{1, 1}}, "crash-loop"},
		{"retry loop between runs", windowsTaskObservation{State: windowsTaskReady, LastResult: 1, RecentResults: []uint32{1, 1}}, "crash-loop"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			got, _ := windowsTaskHealth(fixture.task)
			if got != fixture.want {
				t.Fatalf("status = %q, want %q", got, fixture.want)
			}
		})
	}
}
