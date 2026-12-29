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

	// Only the approved install may authenticate. The manager is absent from
	// the invoking user's PATH and its version command is not permitted.
	sudo := `#!/bin/sh
echo "$*" >> "$CALLS"
case "$*" in
    --version) echo "Sudo version 1.9"; exit 0 ;;
    "apk add bash") ;;
    *) exit 1 ;;
esac
read -r confirmation || exit 1
[ "$confirmation" = confirm ] || exit 1
export PATH="$ROOT_BIN"
exec "$@"
`
	manager := `#!/bin/sh
echo "manager $*" >> "$CALLS"
exit "$INSTALL_STATUS"
`
	if err := os.WriteFile(filepath.Join(userBin, "sudo"), []byte(sudo), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootBin, "apk"), []byte(manager), 0700); err != nil {
		t.Fatal(err)
	}

	input, err := os.CreateTemp(t.TempDir(), "input")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if _, err := input.WriteString("confirm\nconfirm\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := input.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = input
	defer func() { os.Stdin = previous }()

	t.Setenv("INSTALL_STATUS", "0")
	if err := RunInstallShellCommand("sudo apk add bash"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INSTALL_STATUS", "1")
	if err := RunInstallShellCommand("sudo apk add bash"); err == nil {
		t.Fatal("installer failure was ignored")
	}

	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	const expected = "--version\napk add bash\nmanager add bash\n"
	if string(data) != expected+expected {
		t.Fatalf("unexpected sudo or manager calls: %q", data)
	}
}
