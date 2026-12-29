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
