package remotecmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxServiceInventoryAcrossStateDirectories(t *testing.T) {
	config := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("DISPLAY", ":9")
	t.Setenv("XDG_CURRENT_DESKTOP", "fixture")
	t.Setenv("FLATPAK_ID", "")

	installation, err := currentLinuxServiceInstallation()
	if err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(t.TempDir(), "primary's state")
	qualification := filepath.Join(t.TempDir(), `qualification "state" $test% \`)
	broker := filepath.Join(t.TempDir(), "local broker")
	stale := filepath.Join(t.TempDir(), "outdated worker")
	for _, fixture := range []struct {
		root, role, manager, path string
		disabled                  bool
	}{
		{primary, "worker", "systemd", filepath.Join(config, "systemd", "user"), false},
		{qualification, "worker", "xdg-autostart", filepath.Join(config, "autostart"), true},
		{broker, "broker", "systemd", filepath.Join(config, "systemd", "user"), false},
		{stale, "worker", "systemd", filepath.Join(config, "systemd", "user"), false},
	} {
		name := remoteServiceName(fixture.root, fixture.role)
		extension := ".service"
		if fixture.manager == "xdg-autostart" {
			extension = ".desktop"
		}
		definition, err := installation.definition(filepath.Join(fixture.path, name+extension), name, fixture.root, fixture.role, fixture.manager)
		if err != nil {
			t.Fatal(err)
		}
		content := definition.content
		if fixture.root == stale {
			content = strings.Replace(content, installation.fingerprint, strings.Repeat("a", 64), 1)
		}
		if fixture.disabled {
			content += "Hidden=true\n"
		}
		writeLinuxRegistrationFixture(t, definition.path, content)
	}

	systemdDirectory := filepath.Join(config, "systemd", "user")
	t.Setenv("SERVICE_FIXTURE_SYSTEMD_DIR", systemdDirectory)
	t.Setenv("SERVICE_FIXTURE_BROKER", remoteServiceName(broker, "broker")+".service")
	writeOpenRCFixtureTool(t, os.Getenv("PATH"), "systemctl", `
test "$1" = --user && test "$2" = show || exit 10
printf 'FragmentPath=%s/%s\nDropInPaths=\nNeedDaemonReload=no\n' "$SERVICE_FIXTURE_SYSTEMD_DIR" "$5"
if test "$5" = "$SERVICE_FIXTURE_BROKER"; then
    printf 'UnitFileState=enabled\nActiveState=activating\nSubState=auto-restart\nResult=exit-code\nNRestarts=8\n'
else
    printf 'UnitFileState=disabled\nActiveState=inactive\nSubState=dead\nResult=success\nNRestarts=0\n'
fi
`)

	registrations, issues := discoverLinuxServices(context.Background())
	if len(issues) != 0 || len(registrations) != 4 {
		t.Fatalf("registrations = %#v, issues = %v", registrations, issues)
	}

	for _, registration := range registrations {
		switch registration.StateDirectory {
		case primary, qualification:
			if registration.Status != "disabled" || registration.State != "current" || !registration.CanEnable || !registration.CanRemove {
				t.Fatalf("disabled registration = %#v", registration)
			}
		case stale:
			if registration.Status != "disabled" || registration.State != "update-required" || registration.CanEnable || !registration.CanRemove || !strings.Contains(registration.Detail, "same state directory") {
				t.Fatalf("stale disabled registration = %#v", registration)
			}
		case broker:
			if registration.Status != "crash-loop" || registration.State != "current" || registration.CanEnable || !registration.CanRemove {
				t.Fatalf("broker registration = %#v", registration)
			}
		default:
			t.Fatalf("unknown registration = %#v", registration)
		}
	}
	name := remoteServiceName(qualification, "worker") + ".desktop"
	content, err := os.ReadFile(filepath.Join(config, "autostart", name))
	if err != nil {
		t.Fatal(err)
	}
	writeLinuxRegistrationFixture(t, filepath.Join(os.Getenv("HOME"), ".config", "autostart", name), string(content))
	registrations, issues = discoverLinuxServices(context.Background())
	if len(issues) != 0 || len(registrations) != 5 {
		t.Fatalf("duplicate discovery = %#v, %v", registrations, issues)
	}
	for _, row := range registrations {
		if row.StateDirectory == qualification && (row.CanEnable || row.CanRemove) {
			t.Fatalf("ambiguous registration offered an action: %#v", row)
		}
	}
}

func TestLinuxRegistrationRemovalRecognizesStaleExecutable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := filepath.Join(t.TempDir(), `worker's -- state "quoted"`)
	name := remoteServiceName(root, "worker")
	for _, manager := range []string{"systemd", "openrc", "xdg-autostart"} {
		t.Run(manager, func(t *testing.T) {
			base := t.TempDir()
			path := filepath.Join(base, "systemd", "user", name+".service")
			if manager == "openrc" {
				path = filepath.Join(base, "rc", "init.d", name)
			}
			if manager == "xdg-autostart" {
				path = filepath.Join(base, "autostart", name+".desktop")
			}
			old := linuxServiceInstallation{executable: filepath.Join(base, "retired bin", "dockpipe"), fingerprint: strings.Repeat("a", 64)}
			before, err := old.definition(path, name, root, "worker", manager)
			if err != nil {
				t.Fatal(err)
			}
			current := linuxServiceInstallation{executable: filepath.Join(base, "current bin", "dockpipe"), fingerprint: strings.Repeat("b", 64)}
			after, err := current.definition(path, name, root, "worker", manager)
			if err != nil {
				t.Fatal(err)
			}

			if !matchesLinuxRegistration(after, []byte(before.content)) {
				t.Fatal("original Dockpipe registration was rejected after moving the executable")
			}
			if matchesLinuxRegistration(after, []byte(before.content+"\n# edited\n")) {
				t.Fatal("customized service was accepted")
			}
		})
	}
}

func TestLinuxSystemdEnableVerifiesDisabledUnitAndOverrides(t *testing.T) {
	tools := t.TempDir()
	t.Setenv("PATH", tools)
	root := t.TempDir()
	name := remoteServiceName(root, "worker")
	path := filepath.Join(t.TempDir(), name+".service")
	installation := linuxServiceInstallation{executable: "/opt/dockpipe", fingerprint: strings.Repeat("a", 64)}
	definition, err := installation.definition(path, name, root, "worker", "systemd")
	if err != nil {
		t.Fatal(err)
	}
	writeLinuxRegistrationFixture(t, path, definition.content)
	t.Setenv("SERVICE_FIXTURE_UNIT", path)
	calls := filepath.Join(t.TempDir(), "enable")
	t.Setenv("SERVICE_FIXTURE_CALLS", calls)
	writeOpenRCFixtureTool(t, tools, "systemctl", `
if test "$2" = show; then
    printf 'FragmentPath=%s\nDropInPaths=%s\nNeedDaemonReload=no\nUnitFileState=disabled\n' "$SERVICE_FIXTURE_UNIT" "$SERVICE_FIXTURE_OVERRIDE"
elif test "$2" = enable && test "$3" = --now; then
    printf '%s\n' "$4" > "$SERVICE_FIXTURE_CALLS"
else
    exit 10
fi
`)

	ctx := context.Background()
	t.Setenv("SERVICE_FIXTURE_OVERRIDE", "/fixture/override.conf")
	if err := enableLinuxService(ctx, definition); err == nil {
		t.Fatal("accepted a registration with systemd overrides")
	}
	if _, err := os.Lstat(calls); !os.IsNotExist(err) {
		t.Fatalf("enable called with overrides: %v", err)
	}

	t.Setenv("SERVICE_FIXTURE_OVERRIDE", "")
	if err := enableLinuxService(ctx, definition); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(calls)
	if err != nil || string(got) != name+".service\n" {
		t.Fatalf("enabled %q: %v", got, err)
	}
}

func TestLinuxDesktopHealthUsesRegistrationOwnership(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "worker.desktop")
	content := "registration"
	writeLinuxRegistrationFixture(t, path, content)

	owner, err := claimDesktopWorker(context.Background(), root, path, content)
	if err != nil || owner == nil {
		t.Fatalf("could not claim desktop supervisor fixture: %v", err)
	}
	defer owner.Close()

	registration := serviceRegistration{Status: "unknown"}
	inspectLinuxDesktopHealth(root, []byte(content), &registration)
	if registration.Status != "running" {
		t.Fatalf("desktop supervisor status = %#v", registration)
	}

	registration = serviceRegistration{Status: "unknown"}
	inspectLinuxDesktopHealth(root, []byte("different registration"), &registration)
	if registration.Status != "unknown" {
		t.Fatalf("different registration status = %#v", registration)
	}
}

func TestOpenRCServiceInventoryInterpretsRespawnCount(t *testing.T) {
	for _, fixture := range []struct{ value, want string }{
		{"started 00:00:15 (4)", "crash-loop"},
		{"started 00:00:02 (1)", "running"},
		{"failed", "failed"},
		{"crashed", "failed"},
		{"stopped", "stopped"},
	} {
		got, _ := linuxOpenRCHealth("[default]\nworker = "+fixture.value+"\n", "worker")
		if got != fixture.want {
			t.Errorf("OpenRC %q = %q, want %q", fixture.value, got, fixture.want)
		}
	}
}

func writeLinuxRegistrationFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
