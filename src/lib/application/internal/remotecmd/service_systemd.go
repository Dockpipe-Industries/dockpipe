package remotecmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// The worker was checked before publication. Reload the fingerprint-only edit
// so subsequent upgrades can distinguish it from a pending operator change.
func restartStandardSystemdWorker(ctx context.Context, definition serviceDefinition, pending bool) error {
	content, err := readServiceDefinition(definition.path)
	if err != nil || string(content) != definition.content {
		return errors.New("the standard systemd work service file changed before restart; inspect and retry")
	}
	if err := runServiceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "daemon-reload"); err != nil {
		return fmt.Errorf("reload the updated systemd work service: %w", err)
	}
	if err := verifyStandardSystemdWorker(ctx, definition, pending); err != nil {
		return err
	}
	action := "restart"
	if pending {
		action = "start"
	}
	return runServiceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", action, definition.name+".service")
}

func verifyStandardSystemdWorker(ctx context.Context, definition serviceDefinition, pending bool) error {
	// Inspect the manager without applying pending changes. If the manager
	// reports that files changed, leave the update for explicit review.
	command := serviceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "show", "--all",
		"--property=FragmentPath,DropInPaths,UnitFileState,NeedDaemonReload,ActiveState", definition.name+".service")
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
	if properties["NeedDaemonReload"] != "no" {
		return errors.New("the systemd work service has unapplied configuration; review it in Connection settings")
	}
	if state := properties["UnitFileState"]; state != "enabled" && state != "enabled-runtime" {
		return errors.New("work service is not enabled in systemd; review it in Connection settings")
	}

	if state := properties["ActiveState"]; pending && state != "inactive" && state != "failed" {
		return errors.New("systemd could not confirm the worker is stopped after an interrupted update; review its version before restarting it")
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
