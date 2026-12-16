package remotecmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Both roles can share the state directory. Never remove pairing or configuration.
func manageRegistration(ctx context.Context, root, role, name, manager string, enable bool) error {
	if role != "broker" && role != "worker" {
		return errors.New("service role must be broker or worker")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}

	if name != "" && name != remoteServiceName(root, role) {
		return errors.New("the selected registration does not match the role and state directory")
	}

	// A retired qualification directory may already be gone. There is no
	// state left to lock or clean up. Only remove a verified named registration.
	_, statErr := os.Stat(root)
	orphaned := os.IsNotExist(statErr) && !enable && name != ""
	if !orphaned {
		unlock, err := lockService(root)
		if err != nil {
			return err
		}
		defer unlock()
	}

	removingNamedTask := !enable && manager == "task-scheduler" && name != ""
	if role == "worker" && !removingNamedTask {
		boot, err := describeBootWorkerService(root)
		if err != nil {
			return err
		}
		if boot != nil {
			return errors.New("use Windows Services to manage the Windows boot worker")
		}
	} else if enable {
		if err := requireLocalBroker(root); err != nil {
			return err
		}
	}

	definition, err := selectedService(ctx, root, role, manager, enable)
	if err != nil {
		return err
	}
	if enable {
		return enableRegistration(ctx, root, definition)
	}
	if err := removeRegistration(ctx, definition, runtime.GOOS); err != nil {
		return fmt.Errorf("remove %s service: %w", role, err)
	}

	if orphaned {
		return nil
	}
	if role == "worker" && definition.manager == "" && runtime.GOOS == "linux" {
		if err := clearSystemdWorkerActivation(root); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(root, role+"-service-update.json")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func removeRegistration(ctx context.Context, definition serviceDefinition, platform string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if definition.manager == "task-scheduler" {
		return uninstallWindowsServiceTask(ctx, definition)
	}

	previous, err := readServiceDefinition(definition.path)
	if err != nil {
		return err
	}
	_, managed := refreshWorkerServiceDefinition(string(previous), definition.content)
	if !managed && platform == "darwin" {
		managed = matchesLaunchAgentRegistration(ctx, definition, previous)
	}
	if !managed && platform == "linux" {
		managed = matchesLinuxRegistration(definition, previous)
	}
	if !managed {
		return errors.New("registration is customized or belongs to another installation; inspect it in the system service manager")
	}

	systemd := false
	switch {
	case definition.manager == "xdg-autostart":
		// The desktop supervisor watches this file and exits on removal.
	case definition.manager == "openrc":
		err = changeOpenRCWorker(ctx, definition, uninstallService)
	case platform == "darwin":
		err = bootoutService(ctx, definition)
	case platform == "linux":
		systemd = true
		err = disableSystemdService(ctx, definition)
	default:
		return errors.New("unsupported user service manager")
	}
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := readServiceDefinition(definition.path)
	if err != nil || !bytes.Equal(current, previous) {
		return errors.New("registration changed while stopping the service; inspect it before retrying")
	}
	if err := os.Remove(definition.path); err != nil {
		return err
	}
	if systemd {
		return runServiceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", "daemon-reload")
	}
	return nil
}

func bootoutService(ctx context.Context, definition serviceDefinition) error {
	target := launchAgentDomain() + "/" + definition.name
	loaded, err := readLaunchAgentCommand(ctx, "launchctl", "print", target)
	if launchctlExitCode(err, launchctlJobNotFound) {
		// A failed update can leave only the restored plist.
		return nil
	}
	if err != nil {
		return err
	}
	if loadedWorkerLaunchAgentFields(string(loaded))["path"] != definition.path {
		return errors.New("launchd reports a different registration path")
	}
	_, err = readLaunchAgentCommand(ctx, "launchctl", "bootout", target)
	return err
}
