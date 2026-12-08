//go:build windows

package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestWindowsServiceTaskRoundTripsQuotedArgumentsAndOwner(t *testing.T) {
	const owner = "S-1-5-21-1-2-3-1001"
	arguments := []string{
		`C:\Program Files\Dockpipe & Tools\dockpipe-worker.exe`,
		"--cli", `C:\Program Files\Dockpipe & Tools\dockpipe.exe`,
		"--state", `C:\Private State\Bjørn\`,
		"--role", "broker",
	}
	definition, err := buildWindowsServiceTask(owner, "com.dockpipe.remote.broker.test", arguments, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	task, err := windowsTaskSemantics(definition)
	if err != nil {
		t.Fatal(err)
	}

	if got := task[windowsTaskOwnerPath]; got != owner {
		t.Fatalf("principal owner = %q, want %q", got, owner)
	}
	if got := task["/Task/Triggers/LogonTrigger/UserId"]; got != owner {
		t.Fatalf("logon trigger owner = %q, want %q", got, owner)
	}
	if got := task["/Task/Triggers/RegistrationTrigger/Repetition/Interval"]; got != "1m0s" {
		t.Fatalf("registration repetition interval = %q, want 1m0s", got)
	}
	if got := task["/Task/Principals/Principal/LogonType"]; got != "InteractiveToken" {
		t.Fatalf("logon type = %q, want InteractiveToken", got)
	}
	if !strings.Contains(definition, "<RunLevel>LeastPrivilege</RunLevel>") {
		t.Fatal("the authored task must explicitly request least privilege")
	}
	if _, present := task["/Task/Principals/Principal/RunLevel"]; present {
		t.Fatal("semantic readback must accept Task Scheduler omitting the default least privilege setting")
	}
	if got := task["/Task/Settings/ExecutionTimeLimit"]; got != "0s" {
		t.Fatalf("execution time limit = %q, want 0s", got)
	}
	if got := task["/Task/Settings/RestartOnFailure/Count"]; got != "3" {
		t.Fatalf("restart count = %q, want 3", got)
	}
	if got := task["/Task/Actions/Exec/Command"]; !strings.EqualFold(got, arguments[0]) {
		t.Fatalf("registered executable = %q, want %q", got, arguments[0])
	}
	var parsed []string
	if err := json.Unmarshal([]byte(task["/Task/Actions/Exec/Arguments"]), &parsed); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(parsed, arguments[1:]) {
		t.Fatalf("registered arguments = %q, want %q", parsed, arguments[1:])
	}
}

func TestWindowsServiceTaskSemanticReadback(t *testing.T) {
	const owner = "S-1-5-21-1-2-3-1001"
	definition, err := buildWindowsServiceTask(owner, "com.dockpipe.remote.worker.test",
		[]string{`C:\Dockpipe\dockpipe.exe`, "remote", "worker", "--state", `C:\Private State`},
		strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	readback := strings.NewReplacer(
		"<RegistrationInfo>", "<RegistrationInfo><Author>Scheduler account</Author>",
		"<Enabled>true</Enabled>", "<Enabled>1</Enabled>",
		"<StopAtDurationEnd>false</StopAtDurationEnd>", "",
		"<Interval>PT5M</Interval>", "<Interval>PT300S</Interval>",
		"<Interval>PT1M</Interval>", "<Interval>PT60S</Interval>",
		"<Settings>", "<Settings><IdleSettings><StopOnIdleEnd>true</StopOnIdleEnd></IdleSettings><Hidden>false</Hidden>",
	).Replace(definition)
	readback = "<?xml version=\"1.0\" encoding=\"UTF-16\"?>\r\n" + readback
	if matches, err := compareWindowsTask(readback, definition); err != nil || !matches {
		t.Fatalf("equivalent scheduler XML did not match: matches=%t err=%v", matches, err)
	}

	for _, test := range []struct {
		name string
		from string
		to   string
	}{
		{"other owner", owner, "S-1-5-21-1-2-3-1002"},
		{"privilege escalation", "<RunLevel>LeastPrivilege</RunLevel>", "<RunLevel>HighestAvailable</RunLevel>"},
		{"password logon", "InteractiveToken", "Password"},
		{"automatic startup removed", "<LogonTrigger>", "<LogonTrigger><EndBoundary>2026-01-01T00:00:00</EndBoundary>"},
		{"registration repetition changed", "<Interval>PT60S</Interval>", "<Interval>PT2M</Interval>"},
		{"registration repetition limited", "<Interval>PT60S</Interval>", "<Interval>PT60S</Interval><Duration>PT10M</Duration>"},
		{"parallel runs", "<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>", "<MultipleInstancesPolicy>Parallel</MultipleInstancesPolicy>"},
		{"different scheduling engine", "<UseUnifiedSchedulingEngine>true</UseUnifiedSchedulingEngine>", "<UseUnifiedSchedulingEngine>false</UseUnifiedSchedulingEngine>"},
		{"execution duration omitted", "<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>", ""},
		{"extra executable", "</Exec>", "</Exec><Exec><Command>C:\\Other.exe</Command></Exec>"},
		{"different fingerprint", strings.Repeat("b", 64), strings.Repeat("c", 64)},
	} {
		t.Run(test.name, func(t *testing.T) {
			drift := strings.Replace(readback, test.from, test.to, 1)
			if drift == readback {
				t.Fatal("test did not edit the generated definition")
			}
			if matches, err := compareWindowsTask(drift, definition); err != nil || matches {
				t.Fatalf("semantic drift did not return a mismatch: matches=%t err=%v", matches, err)
			}
		})
	}
}

func TestWindowsServiceTaskMatchesNativeLogonTriggerAccount(t *testing.T) {
	const owner = "S-1-5-21-1-2-3-1001"
	const qualifiedAccount = `TESTPC\ScheduleOwner`
	definition, err := buildWindowsServiceTask(owner, "com.dockpipe.remote.worker.test",
		[]string{`C:\Dockpipe\dockpipe.exe`, "remote", "worker", "--state", `C:\Private State`},
		strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	want, err := windowsTaskSemantics(definition)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name         string
		triggerUser  string
		currentOwner string
		lookupError  error
		matches      bool
	}{
		{name: "native account form", triggerUser: `testpc\scheduleowner`, currentOwner: owner, matches: true},
		{name: "same username on another domain", triggerUser: `OTHER\ScheduleOwner`, currentOwner: owner},
		{name: "another local account", triggerUser: `TESTPC\AnotherUser`, currentOwner: owner},
		{name: "ambiguous unqualified username", triggerUser: "ScheduleOwner", currentOwner: owner},
		{name: "different current SID", triggerUser: qualifiedAccount, currentOwner: "S-1-5-21-1-2-3-1002"},
		{name: "unavailable account resolution", triggerUser: qualifiedAccount, lookupError: errors.New("cannot resolve account")},
	} {
		t.Run(test.name, func(t *testing.T) {
			readback := strings.Replace(definition, "<UserId>"+owner+"</UserId>", "<UserId>"+test.triggerUser+"</UserId>", 1)
			readback = strings.NewReplacer(
				"<RunLevel>LeastPrivilege</RunLevel>", "",
				"<RunOnlyIfIdle>false</RunOnlyIfIdle>", "<IdleSettings><StopOnIdleEnd>true</StopOnIdleEnd><RestartOnIdle>false</RestartOnIdle></IdleSettings>",
				"<RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>", "",
			).Replace(readback)
			found, err := windowsTaskSemantics(readback)
			if err != nil {
				t.Fatal(err)
			}
			matches, err := matchWindowsTaskDefinitions(found, want, func() (string, string, error) {
				return test.currentOwner, qualifiedAccount, test.lookupError
			})
			if matches != test.matches || !errors.Is(err, test.lookupError) {
				t.Fatalf("native scheduler comparison: matches=%t err=%v", matches, err)
			}
		})
	}
}

func TestWindowsServiceTaskRejectsSchedulerSubstitutions(t *testing.T) {
	for _, path := range []string{`C:\%TEMP%\state`, `C:\$(Arg0)\state`, "C:\\some\nstate"} {
		_, err := buildWindowsServiceTask("S-1-5-21-1-2-3-1001", "test-worker",
			[]string{`C:\Dockpipe\dockpipe.exe`, "remote", "worker", "--state", path}, strings.Repeat("a", 64))
		if err == nil {
			t.Fatalf("scheduler interpolation was accepted in %q", path)
		}
	}
}

func TestWindowsAutomaticWorkerRefreshArmsBeforeStopping(t *testing.T) {
	const owner = "S-1-5-21-1-2-3-1001"
	const name = "com.dockpipe.remote.worker.test"
	args := []string{`C:\Dockpipe\dockpipe-worker.exe`, "--cli", `C:\Dockpipe\dockpipe.exe`, "--state", `C:\state`}
	expected, err := buildWindowsServiceTask(owner, name, args, strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	previous := strings.Replace(expected, strings.Repeat("b", 64), strings.Repeat("a", 64), 1)
	failure := errors.New("simulated scheduler failure")

	for _, tc := range []struct {
		name      string
		incumbent string
		failStep  int
		want      []string
	}{
		{"running", "{11111111-1111-1111-1111-111111111111}", 0, []string{"register suppressed", "arm", "stop incumbent"}},
		{"arming fails", "{11111111-1111-1111-1111-111111111111}", 2, []string{"register suppressed", "arm"}},
		{"restart fails", "{11111111-1111-1111-1111-111111111111}", 3, []string{"register suppressed", "arm", "stop incumbent", "demand start"}},
		{"idle", "", 0, []string{"register suppressed", "arm", "demand start"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []string
			schedule := func(_ context.Context, request windowsTaskRequest) (windowsTaskResponse, error) {
				response := windowsTaskResponse{Exists: true}
				switch {
				case request.Action == "register" && !request.ArmRegistration && request.Current == previous:
					steps = append(steps, "register suppressed")
					response.XML = expected
				case request.Action == "start" && request.ArmRegistration && !request.Restart && request.Current == expected:
					steps = append(steps, "arm")
					response.XML = expected
				case request.Action == "start" && !request.Restart && request.Current == expected && request.StopInstance != "":
					if request.StopInstance != tc.incumbent {
						t.Fatalf("stop would target a different instance: %s", request.StopInstance)
					}
					steps = append(steps, "stop incumbent")
				case request.Action == "start" && !request.Restart && request.Current == expected:
					steps = append(steps, "demand start")
				default:
					t.Fatalf("unexpected task operation: %+v", request)
				}
				if len(steps) == tc.failStep {
					return windowsTaskResponse{}, failure
				}
				return response, nil
			}
			err := refreshWindowsWorkerTask(context.Background(), owner, name, expected, previous, tc.incumbent, schedule)
			if tc.failStep == 0 && err != nil || tc.failStep != 0 && !errors.Is(err, failure) {
				t.Fatalf("refresh returned %v", err)
			}
			if !slices.Equal(steps, tc.want) {
				t.Fatalf("task operations = %v, want %v", steps, tc.want)
			}
		})
	}
}
