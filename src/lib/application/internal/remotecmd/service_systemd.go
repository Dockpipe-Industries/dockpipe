package remotecmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

func verifyStandardSystemdWorker(ctx context.Context, definition serviceDefinition) error {
	// Reload the manager's filesystem view so newly installed drop-ins
	// participate in the inspection. No service is restarted here.
	if err := runServiceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "daemon-reload"); err != nil {
		return fmt.Errorf("reload the systemd user manager before inspecting the work service: %w", err)
	}
	command := serviceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "show", "--all",
		"--property=FragmentPath,DropInPaths,UnitFileState", definition.name+".service")
	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("inspect the effective systemd work service: %w", err)
	}

	properties := make(map[string]string)
	for _, line := range strings.Split(string(output), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			properties[key] = value
		}
	}
	if paths, ok := properties["DropInPaths"]; !ok || paths != "" {
		return errors.New("work service uses systemd drop-ins or they could not be checked; review it in Connection settings")
	}
	if state := properties["UnitFileState"]; state != "enabled" && state != "enabled-runtime" {
		return errors.New("work service is not enabled in systemd; review it in Connection settings")
	}

	expected, err := os.Stat(definition.path)
	if err != nil {
		return err
	}
	active, err := os.Stat(properties["FragmentPath"])
	if err != nil || !os.SameFile(expected, active) {
		return errors.New("systemd uses a different work service file; review it in Connection settings")
	}
	return nil
}
