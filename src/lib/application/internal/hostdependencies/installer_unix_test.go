//go:build linux || darwin

package hostdependencies

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallerStopsBeforeMutation(t *testing.T) {
	directory := t.TempDir()
	marker := filepath.Join(directory, "installed")
	t.Setenv("PATH", directory)
	t.Setenv("MARKER", marker)

	manager := filepath.Join(directory, "brew")
	script := `#!/bin/sh
if [ "$1" = --version ]; then
    echo "$VERSION_RESPONSE"
    exit "$VERSION_EXIT"
fi
echo "$*" > "$MARKER"
`
	for _, test := range []struct {
		name, version, status string
	}{
		{"missing", "", ""},
		{"unusable", "Homebrew 4.0", "1"},
		{"incompatible", "unsupported", "0"},
		{"available", "Homebrew 4.0", "0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.name != "missing" {
				if err := os.WriteFile(manager, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("VERSION_RESPONSE", test.version)
			t.Setenv("VERSION_EXIT", test.status)

			err := RunInstallShellCommand("brew install example")
			data, readErr := os.ReadFile(marker)
			if test.name == "available" {
				if err != nil || readErr != nil || string(data) != "install example\n" {
					t.Fatalf("install: %v, marker: %q %v", err, data, readErr)
				}
				return
			}

			if err == nil || !strings.Contains(err.Error(), "brew --version") || !os.IsNotExist(readErr) {
				t.Fatalf("expected preflight failure without installation, got %v, marker error %v", err, readErr)
			}
		})
	}
}

func TestInstallerUsesSudoManagerPath(t *testing.T) {
	userBin := t.TempDir()
	rootBin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", userBin)
	t.Setenv("ROOT_BIN", rootBin)
	t.Setenv("CALLS", calls)

	sudo := `#!/bin/sh
if [ "$1" = --version ]; then
    echo "Sudo version 1.9"
    exit 0
fi
export PATH="$ROOT_BIN"
exec "$@"
`
	manager := `#!/bin/sh
echo "$*" >> "$CALLS"
if [ "$1" = --version ]; then
    echo "apk-tools 2.14"
    exit "$PROBE_STATUS"
fi
`
	if err := os.WriteFile(filepath.Join(userBin, "sudo"), []byte(sudo), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootBin, "apk"), []byte(manager), 0700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PROBE_STATUS", "1")
	err := RunInstallShellCommand("sudo apk add bash")
	if err == nil || !strings.Contains(err.Error(), "sudo apk --version") {
		t.Fatalf("expected elevated probe diagnostic, got %v", err)
	}

	t.Setenv("PROBE_STATUS", "0")
	if err := RunInstallShellCommand("sudo apk add bash"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "--version\n--version\nadd bash\n" {
		t.Fatalf("unexpected manager calls: %q", data)
	}
}
