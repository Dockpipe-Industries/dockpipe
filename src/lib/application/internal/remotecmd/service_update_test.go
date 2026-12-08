package remotecmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServiceDefinitionReplacementRequiresExplicitIntent(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("remote user services require Linux or macOS directory durability semantics")
	}
	root := t.TempDir()
	definition := serviceDefinition{path: filepath.Join(root, "remote.service"), content: "new service\n"}
	old := []byte("custom service\n")
	if err := os.WriteFile(definition.path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	if state := inspectServiceDefinition(filepath.Dir(definition.path), definition).State; state != "update-required" {
		t.Fatalf("stale registration: %s", state)
	}
	if err := publishServiceDefinition(context.Background(), definition, false); err == nil {
		t.Fatal("custom service replaced without explicit intent")
	}
	got, _ := os.ReadFile(definition.path)
	if string(got) != string(old) {
		t.Fatal("refusal changed existing service")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := publishServiceDefinition(cancelled, definition, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled replacement: %v", err)
	}
	got, _ = os.ReadFile(definition.path)
	if string(got) != string(old) {
		t.Fatal("cancellation changed existing service")
	}
	if err := publishServiceDefinition(context.Background(), definition, true); err != nil {
		t.Fatal(err)
	}
	if state := inspectServiceDefinition(filepath.Dir(definition.path), definition).State; state != "current" {
		t.Fatalf("replacement registration: %s", state)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatal("temporary service files leaked")
	}
}

func TestServiceDefinitionRejectsLinksAndOversizedFiles(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("preserve me"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "remote.service")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	definition := serviceDefinition{path: link, content: "replacement"}
	if err := publishServiceDefinition(context.Background(), definition, true); err == nil {
		t.Fatal("linked definition accepted")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "preserve me" {
		t.Fatal("symlink target modified")
	}
	definition.path = filepath.Join(root, "large.service")
	if err := os.WriteFile(definition.path, make([]byte, maxServiceDefinitionBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishServiceDefinition(context.Background(), definition, true); err == nil {
		t.Fatal("oversized definition accepted")
	}
}

func TestExecutableFingerprintDetectsUpgradeAtSamePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dockpipe")
	if err := os.WriteFile(path, []byte("old executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	old, err := executableFingerprint(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("new executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	fresh, err := executableFingerprint(path)
	if err != nil || old == fresh {
		t.Fatalf("same-path upgrade not detected: %v", err)
	}
}

func TestServiceUpdateRestartsAndRetainsFailureForRetry(t *testing.T) {
	if runtime.GOOS != "linux" || !systemdWorkerAvailable(context.Background(), false) {
		t.Skip("systemd fixture")
	}
	root := privateConnectionDirectory(t)
	tools := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", tools)
	t.Setenv("DOCKPIPE_SERVICE_TEST_ROOT", root)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$DOCKPIPE_SERVICE_TEST_ROOT/calls"
if [ "$2" = restart ] && [ -f "$DOCKPIPE_SERVICE_TEST_ROOT/fail" ]; then
    exit 1
fi
`
	if err := os.WriteFile(filepath.Join(tools, "systemctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	credential := []byte("fixture credential must remain unchanged")
	if err := os.WriteFile(filepath.Join(root, "worker.json"), credential, 0o600); err != nil {
		t.Fatal(err)
	}
	definition, err := prepareService(context.Background(), root, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(definition.path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definition.path, []byte("old service"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installService(context.Background(), root, "worker"); err == nil {
		t.Fatal("implicit service replacement accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(err) {
		t.Fatal("refused replacement contacted service manager")
	}
	if err := os.WriteFile(filepath.Join(root, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installServiceWithReplacement(context.Background(), root, "worker", true); err == nil {
		t.Fatal("restart failure was swallowed")
	}
	if state := describeService(root, "worker").State; state != "update-required" {
		t.Fatalf("failed activation presented as complete: %s", state)
	}
	if err := installService(context.Background(), root, "worker"); err == nil {
		t.Fatal("incomplete replacement retried without restart intent")
	}
	if err := os.Remove(filepath.Join(root, "fail")); err != nil {
		t.Fatal(err)
	}
	if err := installServiceWithReplacement(context.Background(), root, "worker", true); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(filepath.Join(root, "calls"))
	if strings.Count(string(calls), "--user restart ") != 2 {
		t.Fatalf("replacement did not restart on both attempts: %s", calls)
	}
	if state := describeService(root, "worker").State; state != "current" {
		t.Fatalf("completed update: %s", state)
	}
	got, _ := os.ReadFile(filepath.Join(root, "worker.json"))
	if string(got) != string(credential) {
		t.Fatal("service update changed worker identity")
	}
}

func TestServiceReplaceFlagCannotChangeOtherOperations(t *testing.T) {
	if err := Run([]string{"pairing-open", "--replace"}, nil); err == nil {
		t.Fatal("service replacement flag accepted for pairing")
	}
}

func TestAutomaticServiceUpdateOnlyAppliesToWorkers(t *testing.T) {
	for _, args := range [][]string{
		{"info", "--update"},
		{"service", "--role", "broker", "--update"},
		{"service", "--role", "worker", "--update", "--replace"},
	} {
		if err := Run(args, nil); err == nil || !strings.Contains(err.Error(), "--update requires") {
			t.Fatalf("unexpected outcome for %q: %v", args, err)
		}
	}
}

func TestAutomaticWorkerUpdatePreservesEnvironmentAndCustomDefinitions(t *testing.T) {
	oldDigest, newDigest := strings.Repeat("a", 64), strings.Repeat("b", 64)
	t.Setenv("PATH", "/developer/bin")
	old := launchAgent("worker", []string{"/opt/dockpipe", "remote", "worker"}, "/tmp/worker.log", "")
	old = strings.Replace(old, "<plist version=", "<!-- Dockpipe executable sha256: "+oldDigest+" -->\n<plist version=", 1)

	t.Setenv("PATH", "/usr/bin")
	expected := launchAgent("worker", []string{"/opt/dockpipe", "remote", "worker"}, "/tmp/worker.log", "")
	expected = strings.Replace(expected, "<plist version=", "<!-- Dockpipe executable sha256: "+newDigest+" -->\n<plist version=", 1)

	updated, managed := refreshWorkerServiceDefinition(old, expected)
	if !managed || updated != strings.ReplaceAll(old, oldDigest, newDigest) {
		t.Fatalf("automatic update did not retain the installed PATH: %q", updated)
	}
	if current, managed := refreshWorkerServiceDefinition(updated, expected); !managed || current != updated {
		t.Fatal("an environment-only difference would update an already-current worker")
	}
	for _, custom := range []string{
		strings.Replace(old, "/opt/dockpipe", "/other/dockpipe", 1),
		strings.Replace(old, "<integer>10</integer>", "<integer>60</integer>", 1),
	} {
		if _, managed := refreshWorkerServiceDefinition(custom, expected); managed {
			t.Fatalf("automatic update accepted a customized registration: %q", custom)
		}
	}
}

func TestAutomaticSystemdUpdateRejectsAdditionalEnvironmentAssignments(t *testing.T) {
	previous := "# Dockpipe executable sha256: " + strings.Repeat("a", 64) +
		"\n" + systemdUnitWithPath([]string{"/opt/dockpipe", "remote", "worker"}, "/custom/bin")
	expected := "# Dockpipe executable sha256: " + strings.Repeat("b", 64) +
		"\n" + systemdUnitWithPath([]string{"/opt/dockpipe", "remote", "worker"}, "/usr/bin")
	modified := strings.Replace(previous, `Environment="PATH=/custom/bin"`, `Environment="PATH=/custom/bin" "EXTRA=custom"`, 1)
	if _, managed := refreshWorkerServiceDefinition(modified, expected); managed {
		t.Fatal("automatic update accepted an extra systemd environment assignment")
	}
}

func TestBootWorkerRequiresExplicitAbsoluteState(t *testing.T) {
	for _, args := range [][]string{
		{"worker-service"},
		{"worker-service", "--state", "relative-state"},
	} {
		err := Run(args, nil)
		if err == nil || !strings.Contains(err.Error(), "requires an explicit absolute worker state directory") {
			t.Fatalf("expected an invalid service state error for %q, got %v", args, err)
		}
	}
}

func TestLaunchAgentUpdateReloadsAndPropagatesFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("DOCKPIPE_SERVICE_TEST_ROOT", root)
	script := `#!/bin/sh
root=$DOCKPIPE_SERVICE_TEST_ROOT
case "$1" in
    print)
        case "$2" in
            */test-service)
                printf '%s\n' inspect >> "$root/calls"
                [ -f "$root/unloaded" ] && exit 113
                if [ -f "$root/loaded-job" ]; then /bin/cat "$root/loaded-job"; fi
                ;;
            *) printf '%s\n' domain >> "$root/calls" ;;
        esac
        ;;
    bootout)
        printf '%s\n' bootout >> "$root/calls"
        [ -f "$root/fail" ] && exit 1
        : > "$root/unloaded"
        ;;
    bootstrap)
        printf '%s\n' bootstrap >> "$root/calls"
        if [ -f "$root/transient" ]; then
            /bin/rm "$root/transient"
            echo "Bootstrap failed: 5" >&2
            exit 5
        fi
        /bin/rm -f "$root/unloaded"
        ;;
    kickstart) printf '%s\n' kickstart >> "$root/calls" ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(root, "launchctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plutil"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := serviceDefinition{name: "test-service", path: filepath.Join(root, "service.plist")}
	if err := activateServiceForPlatform(context.Background(), definition, true, "darwin"); err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(filepath.Join(root, "calls"))
	if string(calls) != "domain\ninspect\nbootout\nbootstrap\n" {
		t.Fatalf("loaded agent was not replaced: %s", calls)
	}
	if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := activateServiceForPlatform(context.Background(), definition, true, "darwin"); err == nil {
		t.Fatal("agent unload failure was swallowed")
	}
	calls, _ = os.ReadFile(filepath.Join(root, "calls"))
	if string(calls) != "domain\ninspect\nbootout\n" {
		t.Fatalf("bootstrap continued after unload failure: %s", calls)
	}

	if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	definition.args = []string{"/opt/dockpipe", "remote", "worker", "--state", "/var/state/work service"}
	logPath := filepath.Join(definition.args[4], "worker.log")
	definition.content = launchAgent(definition.name, definition.args, logPath, "")
	loadedJob := fmt.Sprintf("gui/501/test-service = {\n\tpath = %s\n\ttype = LaunchAgent\n"+
		"\tprogram = %s\n\targuments = {\n\t\t%s\n\t}\n\tstdout path = %s\n\tstderr path = %s\n"+
		"\tenvironment = {\n\t\tPATH => %s\n\t\tXPC_SERVICE_NAME => test-service\n\t}\n\tminimum runtime = 10\n\tproperties = keepalive | runatload | inferred program\n}\n",
		definition.path, definition.args[0], strings.Join(definition.args, "\n\t\t"), logPath, logPath, root)
	loadedPath := filepath.Join(root, "loaded-job")
	if err := os.WriteFile(loadedPath, []byte(loadedJob), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := activateLaunchAgent(context.Background(), definition, updateStandardWorker, false); err != nil {
		t.Fatal(err)
	}
	calls, _ = os.ReadFile(filepath.Join(root, "calls"))
	if string(calls) != "domain\ninspect\nkickstart\n" {
		t.Fatalf("in-place worker update unloaded the agent: %s", calls)
	}

	if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, customized := range []string{
		strings.Replace(loadedJob, "/opt/dockpipe", "/custom/worker", 1),
		strings.Replace(loadedJob, "PATH => "+root, "PATH => /custom/bin", 1),
	} {
		if err := os.WriteFile(loadedPath, []byte(customized), 0o600); err != nil {
			t.Fatal(err)
		}
		err := activateLaunchAgent(context.Background(), definition, updateStandardWorker, false)
		if !errors.Is(err, errLoadedWorkerLaunchAgentMismatch) {
			t.Fatalf("expected the loaded custom job to require review, got %v", err)
		}
	}
	calls, _ = os.ReadFile(filepath.Join(root, "calls"))
	if string(calls) != "domain\ninspect\ndomain\ninspect\n" {
		t.Fatalf("a customized loaded agent was modified: %s", calls)
	}

	if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	activeJob := strings.Replace(loadedJob, "\n\ttype =", "\n\tpid = 281\n\ttype =", 1)
	if err := os.WriteFile(loadedPath, []byte(activeJob), 0o600); err != nil {
		t.Fatal(err)
	}
	err := activateLaunchAgent(context.Background(), definition, updateStandardWorker, true)
	if !errors.Is(err, errActiveWorkerAfterInterruptedUpdate) {
		t.Fatalf("expected a pending update to preserve the running job, got %v", err)
	}
	calls, _ = os.ReadFile(filepath.Join(root, "calls"))
	if string(calls) != "domain\ninspect\n" {
		t.Fatalf("the already running LaunchAgent was modified: %s", calls)
	}

	if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "fail")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "transient"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := activateServiceForPlatform(context.Background(), definition, true, "darwin"); err != nil {
		t.Fatal(err)
	}
	calls, _ = os.ReadFile(filepath.Join(root, "calls"))
	if string(calls) != "domain\ninspect\nbootout\nbootstrap\ninspect\nbootstrap\n" {
		t.Fatalf("bootstrap was not reconciled and retried: %s", calls)
	}

	if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	definition.content = "replacement definition"
	if err := os.WriteFile(definition.path, []byte(definition.content), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := []byte("previous definition")
	activationErr := errors.New("fixture replacement failed")
	err = recoverLaunchAgent(context.Background(), definition, previous, launchAgentBootstrapError{activationErr})
	if !errors.Is(err, activationErr) || !errors.Is(err, errUnverifiedLaunchAgentDuringRecovery) {
		t.Fatalf("activation failure or unverified job was lost: %v", err)
	}
	content, err := os.ReadFile(definition.path)
	if err != nil || string(content) != string(previous) {
		t.Fatalf("previous definition was not restored: %q, %v", content, err)
	}
	calls, readErr := os.ReadFile(filepath.Join(root, "calls"))
	if readErr != nil || string(calls) != "domain\ninspect\n" {
		t.Fatalf("an unverified job should not be stopped during rollback: %s, %v", calls, readErr)
	}

	if err := os.WriteFile(filepath.Join(root, "calls"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unloaded"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definition.path, []byte(definition.content), 0o600); err != nil {
		t.Fatal(err)
	}
	err = recoverLaunchAgent(context.Background(), definition, previous, launchAgentBootstrapError{activationErr})
	if !errors.Is(err, activationErr) || !strings.Contains(err.Error(), "restored and loaded") {
		t.Fatalf("recovery should load the previous job when the label is free: %v", err)
	}
	calls, readErr = os.ReadFile(filepath.Join(root, "calls"))
	if readErr != nil || string(calls) != "domain\ninspect\nbootstrap\n" {
		t.Fatalf("the previous job was not restored when the label was free: %s, %v", calls, readErr)
	}

	if err := os.WriteFile(filepath.Join(root, "unloaded"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(root, "worker-service-update.json")
	if err := updateStandardLaunchAgent(context.Background(), definition, previous, pending, false); !errors.Is(err, errUnloadedWorkerLaunchAgent) {
		t.Fatalf("an unloaded worker should require an explicit start: %v", err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("a declined startup check created recovery state: %v", err)
	}

	if err := os.WriteFile(pending, []byte("{\"pending\":true}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := updateStandardLaunchAgent(context.Background(), definition, previous, pending, true); err != nil {
		t.Fatalf("could not recover an unloaded worker after an interrupted update: %v", err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("a successful recovery left a pending marker: %v", err)
	}
}

func TestAutomaticSystemdUpdateChecksEffectiveUnit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd worker registration is specific to Linux")
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("DOCKPIPE_SERVICE_TEST_ROOT", root)
	systemctl := `#!/bin/sh
printf '%s\n' "$2" >> "$DOCKPIPE_SERVICE_TEST_ROOT/calls"
case "$2" in
    restart|start)
        [ ! -e "$DOCKPIPE_SERVICE_TEST_ROOT/worker-systemd-activation.json" ] || exit 91
        exit 0
        ;;
    show)
        printf 'NeedDaemonReload=%s\n' "$DOCKPIPE_SERVICE_TEST_RELOAD"
        printf 'ActiveState=%s\n' "$DOCKPIPE_SERVICE_TEST_CURRENT_STATE"
        printf 'DropInPaths=%s\n' "$DOCKPIPE_SERVICE_TEST_DROP_INS"
        printf 'UnitFileState=%s\n' "$DOCKPIPE_SERVICE_TEST_UNIT_STATE"
        printf 'FragmentPath=%s\n' "$DOCKPIPE_SERVICE_TEST_FRAGMENT"
        ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "systemctl"), []byte(systemctl), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "worker.service")
	oldFingerprint := strings.Repeat("a", 64)
	previous := []byte("# Dockpipe executable sha256: " + oldFingerprint + "\n" +
		systemdUnitWithPath([]string{"/opt/dockpipe", "remote", "worker"}, "/usr/bin"))
	if err := os.WriteFile(path, previous, 0o600); err != nil {
		t.Fatal(err)
	}
	definition := serviceDefinition{role: "worker", path: path, name: "worker", content: string(previous)}

	for _, fixture := range []struct {
		name      string
		fragment  string
		dropIns   string
		state     string
		reload    string
		pending   bool
		wantError string
	}{
		{name: "standard", fragment: path, state: "enabled"},
		{name: "pending active", fragment: path, state: "enabled", pending: true, wantError: "confirm the worker is stopped"},
		{name: "unapplied drop-in", fragment: path, state: "enabled", reload: "yes", wantError: "unapplied configuration"},
		{name: "drop in", fragment: path, state: "enabled", dropIns: path + ".d/override.conf", wantError: "drop-ins"},
		{name: "disabled", fragment: path, state: "disabled", wantError: "not enabled"},
		{name: "other fragment", fragment: path + ".other", state: "enabled", wantError: "different work service file"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			t.Setenv("DOCKPIPE_SERVICE_TEST_FRAGMENT", fixture.fragment)
			t.Setenv("DOCKPIPE_SERVICE_TEST_DROP_INS", fixture.dropIns)
			t.Setenv("DOCKPIPE_SERVICE_TEST_UNIT_STATE", fixture.state)
			reload := fixture.reload
			if reload == "" {
				reload = "no"
			}
			t.Setenv("DOCKPIPE_SERVICE_TEST_RELOAD", reload)
			t.Setenv("DOCKPIPE_SERVICE_TEST_CURRENT_STATE", "active")
			err := verifyStandardSystemdWorker(context.Background(), definition, fixture.pending)
			if fixture.wantError == "" && err != nil || fixture.wantError != "" && (err == nil || !strings.Contains(err.Error(), fixture.wantError)) {
				t.Fatalf("systemd verification returned %v, want %q", err, fixture.wantError)
			}
		})
	}
	calls, err := os.ReadFile(filepath.Join(root, "calls"))
	if err != nil || string(calls) != strings.Repeat("show\n", 6) {
		t.Fatalf("work service inspection invoked unexpected commands: %s, %v", calls, err)
	}

	// Two successive automatic updates record their own fingerprints
	// without rewriting the unit or asking the manager to reload it.
	t.Setenv("DOCKPIPE_SERVICE_TEST_FRAGMENT", path)
	t.Setenv("DOCKPIPE_SERVICE_TEST_UNIT_STATE", "enabled")
	t.Setenv("DOCKPIPE_SERVICE_TEST_RELOAD", "no")
	pendingPath := filepath.Join(root, "worker-service-update.json")
	for _, fingerprint := range []string{strings.Repeat("b", 64), strings.Repeat("c", 64), oldFingerprint} {
		definition.content = strings.Replace(string(previous), oldFingerprint, fingerprint, 1)
		if state := inspectServiceDefinition(root, definition).State; state != "update-required" {
			t.Fatalf("a new candidate must require an update, got %s", state)
		}
		if err := updateStandardSystemdWorker(context.Background(), root, definition, previous, pendingPath, false); err != nil {
			t.Fatal(err)
		}
		matches, _, err := systemdWorkerActivationMatches(root, previous, definition.content)
		if err != nil || !matches {
			t.Fatalf("the activation record does not match the new candidate: %v", err)
		}
		if state := inspectServiceDefinition(root, definition).State; state != "current" {
			t.Fatalf("the activated systemd worker must report current, got %s", state)
		}
	}
	// A later manual request cannot be hidden by an earlier automatic record.
	t.Setenv("DOCKPIPE_SERVICE_TEST_CURRENT_STATE", "active")
	if err := os.WriteFile(pendingPath, []byte("{\"pending\":true}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := updateStandardSystemdWorker(context.Background(), root, definition, previous, pendingPath, true); err == nil {
		t.Fatal("an automatic activation record wrongly cleared a later manual update")
	}

	// A reply lost after recording an automatic activation needs marker cleanup.
	if err := os.WriteFile(pendingPath, []byte("{\"pending\":true,\"automatic\":true}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := updateStandardSystemdWorker(context.Background(), root, definition, previous, pendingPath, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
		t.Fatalf("the completed pending update was not cleared: %v", err)
	}
	calls, err = os.ReadFile(filepath.Join(root, "calls"))
	if err != nil || string(calls) != strings.Repeat("show\n", 6)+strings.Repeat("show\nrestart\n", 3)+"show\n" {
		t.Fatalf("the worker refresh reloaded or repeated a completed restart: %s, %v", calls, err)
	}
	unit, err := os.ReadFile(path)
	if err != nil || string(unit) != string(previous) {
		t.Fatalf("the worker refresh rewrote the systemd unit: %q, %v", unit, err)
	}
}
