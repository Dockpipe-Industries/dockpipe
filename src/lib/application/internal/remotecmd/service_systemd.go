package remotecmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	remoteio "dockpipe/src/lib/infrastructure/remote"
)

// The fingerprint is a Dockpipe comment. Persist the verified activation
// separately so refreshing a worker never rewrites its unit or reloads the
// user manager. Bind that evidence to the exact preserved unit and candidate.
type systemdWorkerActivation struct {
	UnitSHA256      string `json:"unit_sha256"`
	CandidateSHA256 string `json:"candidate_sha256"`
}

func systemdWorkerReceiptPath(root string) string {
	return filepath.Join(root, "worker-systemd-activation.json")
}

func systemdWorkerActivationFor(previous []byte, candidate string) systemdWorkerActivation {
	return systemdWorkerActivation{
		UnitSHA256:      fmt.Sprintf("%x", sha256.Sum256(previous)),
		CandidateSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(candidate))),
	}
}

func systemdWorkerActivationMatches(root string, previous []byte, candidate string) (matches, recorded bool, err error) {
	var observed systemdWorkerActivation
	if err := remoteio.ReadPrivate(systemdWorkerReceiptPath(root), &observed); err != nil {
		if os.IsNotExist(err) {
			return false, false, nil
		}
		return false, false, fmt.Errorf("read the systemd work service activation record: %w", err)
	}
	expected := systemdWorkerActivationFor(previous, candidate)
	if observed.UnitSHA256 != expected.UnitSHA256 {
		return false, false, nil
	}
	return observed.CandidateSHA256 == expected.CandidateSHA256, true, nil
}

func clearSystemdWorkerActivation(root string) error {
	if err := os.Remove(systemdWorkerReceiptPath(root)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("clear the previous systemd work service activation record: %w", err)
	}
	return nil
}

func updateStandardSystemdWorker(ctx context.Context, root string, definition serviceDefinition, previous []byte, pendingPath string, pending bool) error {
	current, recorded, err := systemdWorkerActivationMatches(root, previous, definition.content)
	if err != nil {
		return err
	}
	if current {
		if !pending {
			return nil
		}

		var marker map[string]bool
		if err := remoteio.ReadPrivate(pendingPath, &marker); err != nil {
			return fmt.Errorf("read the pending systemd work service update: %w", err)
		}
		if marker["automatic"] {
			return os.Remove(pendingPath)
		}
	}

	if !recorded && !pending && string(previous) == definition.content {
		return nil
	}

	if err := verifyStandardSystemdWorker(ctx, definition, pending); err != nil {
		return err
	}
	if err := remoteio.WritePrivate(pendingPath, map[string]bool{"pending": true, "automatic": true}); err != nil {
		return err
	}
	// A previous candidate's record cannot authorize cleanup once a newer
	// candidate might restart the worker. Keep the pending marker first.
	if err := clearSystemdWorkerActivation(root); err != nil {
		return err
	}
	content, err := readServiceDefinition(definition.path)
	if err != nil || !bytes.Equal(content, previous) {
		return errors.New("the standard systemd work service file changed before restart; inspect and retry")
	}

	action := "restart"
	if pending {
		action = "start"
	}
	if err := runServiceManagerCommand(ctx, definition.flatpak, "systemctl", "--user", action, definition.name+".service"); err != nil {
		return fmt.Errorf("%s the systemd work service: %w", action, err)
	}
	if err := remoteio.WritePrivate(systemdWorkerReceiptPath(root), systemdWorkerActivationFor(previous, definition.content)); err != nil {
		return err
	}
	return os.Remove(pendingPath)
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
