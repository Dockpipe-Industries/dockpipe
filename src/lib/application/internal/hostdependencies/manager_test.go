package hostdependencies

import (
	"errors"
	"os"
	"strings"
	"testing"

	"dockpipe/src/lib/domain"
)

func TestInstallerManagers(t *testing.T) {
	for _, test := range []struct {
		platform, command, expected string
	}{
		{"windows", "WinGet.exe install Example.Tool", "winget"},
		{"windows", "Add-WindowsCapability -Online", ""},
		{"macos", "brew install --cask docker", "brew"},
		{"macos", "npm install --global wrangler", "npm"},
		{"deb", "sudo apt-get update && sudo apt-get install -y npm && sudo npm install -g wrangler", "sudo, sudo apt-get"},
		{"deb", "sudo snap install code --classic", "sudo, sudo snap"},
		{"linux", "dnf install git", "dnf"},
		{"linux", "apk add bash", "apk"},
		{"linux", "pacman -S git", "pacman"},
		{"linux", "custom-tool install brew", ""},
		{"linux", "dnf install git || yum install git", ""},
	} {
		t.Run(test.command, func(t *testing.T) {
			var calls []string
			err := checkInstaller(test.command, test.platform, func(name string, elevated bool) (string, error) {
				if elevated {
					name = "sudo " + name
				}
				calls = append(calls, name)
				return "v1.8.0", nil
			})
			if err != nil || strings.Join(calls, ", ") != test.expected {
				t.Fatalf("probes %v, error %v", calls, err)
			}
		})
	}
}

func TestUnavailableManager(t *testing.T) {
	for _, failure := range []error{os.ErrNotExist, os.ErrPermission, errors.New("exit status 1"), nil} {
		err := checkInstaller("winget install Git.Git", "windows", func(string, bool) (string, error) {
			return "incompatible alias", failure
		})
		if err == nil || !strings.Contains(err.Error(), "App Installer") || !strings.Contains(err.Error(), "winget --version") {
			t.Fatalf("expected account-specific remediation, got %v", err)
		}
	}
}

func TestInstallPlatformSelection(t *testing.T) {
	hints := domain.HostDependencyInstallHint{Windows: "win", MacOS: "brew", Deb: "apt", Linux: "generic"}
	for platform, expected := range map[string]string{"windows": "win", "macos": "brew", "deb": "apt", "linux": "generic", "flatpak": "", "freebsd": ""} {
		if got := installHint(platform, hints); got != expected {
			t.Fatalf("%s selected %q, want %q", platform, got, expected)
		}
	}

	hints.Deb = ""
	if installHint("deb", hints) != "generic" {
		t.Fatal("lost generic Linux fallback")
	}
}

func TestInstallerSuppliesMultipleCommands(t *testing.T) {
	if CurrentPlatform() == "flatpak" {
		t.Skip("native installers disabled")
	}

	request := dependencyRequest(t.TempDir())
	request.ApproveSystemChanges = true
	dependencies := request.Workflow.Dependencies.Host
	second := dependencies[0]
	second.Command = "other-tool"
	request.Workflow.Dependencies.Host = append(dependencies, second)

	adapters := missingToolAdapters()
	installs := 0
	adapters.LookupCommand = func(command string) (string, error) {
		if installs == 0 {
			return "", os.ErrNotExist
		}
		return "/fixture/" + command, nil
	}
	adapters.RunInstaller = func(string) error {
		installs++
		return nil
	}

	if err := New(adapters).Check(request); err != nil {
		t.Fatal(err)
	}
	if installs != 1 {
		t.Fatalf("expected one shared installation, got %d", installs)
	}
}
