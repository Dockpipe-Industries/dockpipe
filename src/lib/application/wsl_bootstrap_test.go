//go:build linux || darwin

package application

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWSLInstallerPreflight(t *testing.T) {
	for _, test := range []struct {
		arch, identity, message string
	}{
		{"unsupported", "0", "Unsupported machine"},
		{"arm64", "1000", "requires root"},
		{"x86_64", "0", "working apk"},
	} {
		t.Run(test.arch, func(t *testing.T) {
			directory := t.TempDir()
			for name, value := range map[string]string{"id": test.identity, "uname": test.arch} {
				if err := os.WriteFile(filepath.Join(directory, name), []byte("#!/bin/sh\necho "+value+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}

			script := strings.Replace(defaultWSLInstallDockpipeScript(), "/etc/alpine-release", "$HOME/uname", 1)
			command := exec.Command("/bin/sh", "-c", script)
			command.Env = []string{"PATH=" + directory, "HOME=" + directory}
			output, err := command.CombinedOutput()
			if err == nil || !strings.Contains(string(output), test.message) {
				t.Fatalf("expected %q, got %s (%v)", test.message, output, err)
			}
		})
	}
}
