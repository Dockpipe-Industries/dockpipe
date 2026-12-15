package remotecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServiceUninstallRejectsAmbiguousCommands(t *testing.T) {
	for _, args := range [][]string{
		{"info", "--uninstall"},
		{"service", "--uninstall"},
		{"service", "--role", "both", "--uninstall"},
		{"service", "--role", "worker", "--uninstall", "--update"},
		{"service", "--role", "broker", "--uninstall", "--replace"},
	} {
		if err := Run(append(args, "--state", t.TempDir()), nil); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestServiceUninstallPreservesOtherRoleAndPairing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd fixture")
	}

	root := privateConnectionDirectory(t)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("PATH", root)
	broker, err := prepareService(context.Background(), root, "broker")
	if err != nil {
		t.Fatal(err)
	}
	if err := publishServiceDefinition(context.Background(), broker, false); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_FRAGMENT", broker.path)
	t.Setenv("TEST_UNIT", broker.name+".service")
	script := `#!/bin/sh
case "$*" in
    "--user show --all "*"$TEST_UNIT")
        printf 'FragmentPath=%s\nDropInPaths=\nNeedDaemonReload=no\n' "$TEST_FRAGMENT"
        ;;
    "--user disable --now $TEST_UNIT") : > "$TEST_FRAGMENT.stopped" ;;
    "--user daemon-reload") test ! -e "$TEST_FRAGMENT" ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "systemctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	preserved := []string{"operator.json", "broker.json", "worker.json", "edge.json", "worker-service-update.json", remoteServiceName(root, "worker") + ".service"}
	for _, name := range append(preserved, "broker-service-update.json") {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := Run([]string{"service", "--role", "broker", "--uninstall", "--state", root}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(broker.path + ".stopped"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{broker.path, filepath.Join(root, "broker-service-update.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected removal of %s: %v", path, err)
		}
	}
	for _, name := range preserved {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(data) != name {
			t.Fatalf("changed %s: %v", name, err)
		}
	}
}

func TestServiceUninstallLaunchAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := t.TempDir()
	t.Setenv("PATH", root)
	path := filepath.Join(root, "worker.plist")
	t.Setenv("PLIST", path)
	script := `#!/bin/sh
case "$1" in
    print)
        if [ "$MODE" = "unloaded" ]; then exit 113; fi
        printf '\tpath = %s\n' "$PLIST"
        ;;
    bootout)
        case "$MODE" in
            failed) exit 5 ;;
            changed) echo changed > "$PLIST" ;;
            loaded) echo "$2" > "$PLIST.target" ;;
            *) exit 1 ;;
        esac
        ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "launchctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := serviceDefinition{name: "test-worker", path: path, content: "managed"}
	for _, mode := range []string{"loaded", "unloaded", "failed", "changed", "cancelled", "custom"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MODE", mode)
			content := definition.content
			if mode == "custom" {
				content = "custom"
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				cancel()
			}
			err := removeRegistration(ctx, definition, "darwin")
			remaining, readErr := os.ReadFile(path)
			if mode == "loaded" || mode == "unloaded" {
				if err != nil || !os.IsNotExist(readErr) {
					t.Fatalf("uninstall: %v, registration: %v", err, readErr)
				}
				if mode == "loaded" {
					target, err := os.ReadFile(path + ".target")
					if err != nil || !strings.HasSuffix(string(target), "/test-worker\n") {
						t.Fatalf("unexpected bootout: %q, %v", target, err)
					}
				}
				return
			}

			if mode == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation: %v", err)
			}
			if mode == "changed" {
				content = "changed\n"
			}
			if err == nil || readErr != nil || string(remaining) != content {
				t.Fatalf("unsafe removal: %v, %q, %v", err, remaining, readErr)
			}
		})
	}
}
