package remotecmd

import (
	"context"
	"errors"
	"fmt"
)

func disableSystemdService(ctx context.Context, definition serviceDefinition) error {
	properties, err := linuxSystemdProperties(ctx, definition)
	if err != nil {
		return fmt.Errorf("inspect user unit: %w", err)
	}
	dropIns, inspected := properties["DropInPaths"]
	if !inspected || dropIns != "" || properties["NeedDaemonReload"] != "no" || !systemdUsesLinuxRegistration(definition, properties) {
		return errors.New("systemd uses overrides or a different or unapplied service file. Review it in the user service manager")
	}

	return runServiceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "disable", "--now", definition.name+".service")
}
