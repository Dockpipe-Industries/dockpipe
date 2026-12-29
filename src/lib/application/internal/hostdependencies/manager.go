package hostdependencies

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Only inspect the leading invocation. Later commands may be conditional or
// depend on tools installed by this one. Custom shell programs own their checks.
func checkInstaller(command, platform string, probe func(string, bool) (string, error)) error {
	// Leave explicit alternatives to the approved shell program.
	if strings.Contains(command, "||") {
		return nil
	}

	fields := strings.Fields(command)
	if len(fields) < 2 {
		return nil
	}

	elevated := fields[0] == "sudo"
	if elevated {
		fields = fields[1:]
	}

	manager := fields[0]
	if platform == "windows" {
		manager = strings.TrimSuffix(strings.ToLower(manager), ".exe")
	}

	switch manager {
	case "winget", "brew", "apt", "apt-get", "dnf", "yum", "rpm", "apk", "pacman", "zypper", "snap", "npm":
	default:
		return nil
	}

	if elevated {
		if _, err := probe("sudo", false); err != nil {
			return fmt.Errorf("sudo unavailable for %s on %s: %w. Verify sudo access or install the dependency manually", manager, platform, err)
		}
	}

	version, err := probe(manager, elevated)
	if err == nil && manager == "winget" && !wingetVersion.MatchString(strings.TrimSpace(version)) {
		err = fmt.Errorf("unrecognized WinGet version")
	}
	if err == nil && !managerVersion.MatchString(version) {
		err = fmt.Errorf("unrecognized --version response")
	}
	if err == nil {
		return nil
	}

	remedy := "Check the package manager and PATH for the account running Dockpipe"
	invocation := manager
	if elevated {
		invocation = "sudo " + manager
		remedy = "Check sudo permissions and the elevated PATH"
	} else if manager == "winget" {
		remedy = "Check App Installer and the winget execution alias for the account running Dockpipe"
	}
	return fmt.Errorf("%s unavailable on %s/%s: %w. %s, verify %s --version, or install the dependency manually and rerun", manager, platform, runtime.GOARCH, err, remedy, invocation)
}

var managerVersion = regexp.MustCompile(`[0-9]+[.][0-9]+`)

var wingetVersion = regexp.MustCompile(`^v?[0-9]+[.][0-9]+([.][0-9]+)*([-+][a-zA-Z0-9.-]+)?$`)

type versionOutput struct {
	buffer bytes.Buffer
}

func (output *versionOutput) Write(data []byte) (int, error) {
	const limit = 4096
	remaining := limit - output.buffer.Len()
	output.buffer.Write(data[:min(remaining, len(data))])
	return len(data), nil
}

func probeManager(name string, elevated bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	args := []string{"--version"}
	if elevated {
		args = []string{name, "--version"}
		name = "sudo"
	}

	cmd := exec.CommandContext(ctx, name, args...)
	if elevated {
		// Keep authentication prompts visible while capturing the version.
		cmd.Stderr = os.Stderr
	}

	cmd.WaitDelay = time.Second
	var output versionOutput
	cmd.Stdout = &output
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return output.buffer.String(), err
}
