//go:build windows

package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const windowsTaskFingerprintPrefix = "Dockpipe executable sha256: "
const windowsTaskFingerprintPath = "/Task/RegistrationInfo/Description"

const (
	windowsTaskDisabled = 1
	windowsTaskQueued   = 2
	windowsTaskReady    = 3
	windowsTaskRunning  = 4
)

type windowsTaskObservation struct {
	Error         string   `json:"error,omitempty"`
	Name          string   `json:"name"`
	XML           string   `json:"xml"`
	State         int      `json:"state"`
	Disabled      bool     `json:"disabled"`
	LastResult    uint32   `json:"last_result"`
	RecentResults []uint32 `json:"recent_results"`
}

func discoverWindowsServices(ctx context.Context) ([]serviceRegistration, []string) {
	var rows []serviceRegistration
	var warnings []string
	boot, err := discoverWindowsBootWorker()
	if err != nil {
		warnings = append(warnings, err.Error())
	} else if boot != nil {
		rows = append(rows, *boot)
	}

	owner, err := windowsServiceTaskOwner()
	if err != nil {
		return rows, append(warnings, err.Error())
	}
	inventory, err := runWindowsTaskScheduler(ctx, windowsTaskRequest{Action: "discover"})
	if err != nil {
		return rows, append(warnings, err.Error())
	}

	// The current executable fingerprint is the same for every state directory.
	// Reuse one reviewed definition per role to avoid hashing the binaries again.
	currentByRole := make(map[string]serviceDefinition)
	for _, observation := range inventory.Tasks {
		if err := ctx.Err(); err != nil {
			break
		}

		if observation.Error != "" {
			warnings = append(warnings, observation.Error)
			continue
		}
		actual, err := windowsTaskSemantics(observation.XML)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Could not inspect scheduled task %s.", observation.Name))
			continue
		}
		if actual[windowsTaskOwnerPath] != owner {
			continue
		}

		role, root, err := windowsTaskInvocation(observation.Name, actual)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Scheduled task %s has an unrecognized Dockpipe command.", observation.Name))
			continue
		}

		status, detail := windowsTaskHealth(observation)
		row := serviceRegistration{
			Name: observation.Name, Manager: "task-scheduler", Role: role, StateDirectory: root,
			State: "unavailable", Status: status, Detail: detail,
		}

		if _, _, err := managedWindowsTaskRegistration(observation.Name, owner, actual); err != nil {
			row.Detail = strings.TrimSpace(row.Detail + " Review its customized registration in Task Scheduler.")
			rows = append(rows, row)
			continue
		}
		row.CanRemove = true

		baseline, found := currentByRole[role]
		if !found {
			baseline, _ = prepareService(ctx, root, role)
			currentByRole[role] = baseline
		}
		if baseline.content != "" {
			row.State = windowsTaskDefinitionState(owner, &row, actual, baseline)
			row.CanEnable = row.Status == "disabled" && row.State != "unavailable"
		} else {
			row.Detail = strings.TrimSpace(row.Detail + " This Dockpipe installation cannot prepare the service.")
		}
		rows = append(rows, row)
	}
	return rows, warnings
}

func windowsTaskDefinitionState(owner string, row *serviceRegistration, actual map[string]string, baseline serviceDefinition) string {
	current, err := windowsTaskSemantics(baseline.content)
	if err != nil {
		return "unavailable"
	}

	args := append([]string(nil), baseline.args...)
	args[4] = row.StateDirectory
	fingerprint := strings.TrimPrefix(current[windowsTaskFingerprintPath], windowsTaskFingerprintPrefix)
	xml, err := buildWindowsServiceTask(owner, row.Name, args, fingerprint)
	if err != nil {
		return "unavailable"
	}
	expected, err := windowsTaskSemantics(xml)
	if err != nil {
		return "unavailable"
	}

	delete(actual, windowsTaskEnabledPath)
	matches, err := matchWindowsTaskDefinitions(actual, expected, windowsServiceTaskAccount)
	if err != nil {
		return "unavailable"
	}
	if !matches {
		return "update-required"
	}

	pending := filepath.Join(row.StateDirectory, row.Role+"-service-update.json")
	_, err = os.Lstat(pending)
	switch {
	case err == nil:
		return "update-required"
	case !os.IsNotExist(err):
		return "unavailable"
	default:
		return "current"
	}
}

// Read the task's original paths so discovery and removal still work after an
// installation moves. The task must reconstruct as a managed definition.
func managedWindowsTaskRegistration(name, owner string, actual map[string]string) (string, string, error) {
	if actual[windowsTaskOwnerPath] != owner {
		return "", "", errors.New("task belongs to a different Windows account")
	}
	role, root, err := windowsTaskInvocation(name, actual)
	if err != nil {
		return "", "", err
	}

	args, err := windowsTaskArguments(actual)
	if err != nil {
		return "", "", err
	}
	fingerprint, found := strings.CutPrefix(actual[windowsTaskFingerprintPath], windowsTaskFingerprintPrefix)
	if !found {
		return "", "", errors.New("task lacks the managed executable fingerprint")
	}
	xml, err := buildWindowsServiceTask(owner, name, args, fingerprint)
	if err != nil {
		return "", "", err
	}
	expected, err := windowsTaskSemantics(xml)
	if err != nil {
		return "", "", err
	}
	if actual[windowsTaskEnabledPath] == "false" {
		expected[windowsTaskEnabledPath] = "false"
	}
	matches, err := matchWindowsTaskDefinitions(actual, expected, windowsServiceTaskAccount)
	if err != nil {
		return "", "", err
	}
	if !matches {
		return "", "", errors.New("task uses custom settings; review its registration in Task Scheduler")
	}
	return role, root, nil
}

func windowsTaskArguments(actual map[string]string) ([]string, error) {
	var flags []string
	if err := json.Unmarshal([]byte(actual["/Task/Actions/Exec/Arguments"]), &flags); err != nil {
		return nil, errors.New("unrecognized Windows remote service arguments")
	}
	executable := actual["/Task/Actions/Exec/Command"]
	if !filepath.IsAbs(executable) {
		return nil, errors.New("Windows remote service command is not absolute")
	}
	return append([]string{executable}, flags...), nil
}

func windowsTaskInvocation(name string, actual map[string]string) (string, string, error) {
	args, err := windowsTaskArguments(actual)
	if err != nil {
		return "", "", err
	}
	if len(args) < 5 || args[3] != "--state" || !filepath.IsAbs(args[4]) {
		return "", "", errors.New("task does not identify an absolute Dockpipe state directory")
	}

	root := args[4]
	role := ""
	switch {
	case filepath.Base(args[0]) == "dockpipe-worker.exe" && args[1] == "--cli" && filepath.IsAbs(args[2]):
		if len(args) == 5 {
			role = "worker"
		} else if len(args) == 7 && args[5] == "--role" && args[6] == "broker" {
			role = "broker"
		}
	case len(args) == 5 && args[1] == "remote":
		// Older registrations executed the CLI directly.
		switch args[2] {
		case "worker":
			role = "worker"
		case "serve":
			role = "broker"
		}
	}
	if role == "" || name != remoteServiceName(root, role) {
		return "", "", errors.New("task name does not match the Dockpipe role and state directory")
	}
	return role, root, nil
}

func windowsTaskHealth(task windowsTaskObservation) (string, string) {
	switch {
	case task.Disabled || task.State == windowsTaskDisabled:
		return "disabled", "Use Enable service to resume this scheduled task."
	case task.State == windowsTaskRunning:
		return "running", ""
	}

	if windowsTaskFailed(task.LastResult) && len(task.RecentResults) == 2 &&
		windowsTaskFailed(task.RecentResults[0]) && windowsTaskFailed(task.RecentResults[1]) {
		return "crash-loop", fmt.Sprintf("The two most recent runs failed in the last 10 minutes. Last result 0x%08X.", task.RecentResults[0])
	}
	if windowsTaskFailed(task.LastResult) {
		return "failed", fmt.Sprintf("Last Task Scheduler result 0x%08X. See Task Scheduler for details.", task.LastResult)
	}
	if task.State == windowsTaskQueued {
		return "unknown", "Task Scheduler has queued the next run."
	}
	if task.State == windowsTaskReady {
		return "stopped", ""
	}
	return "unknown", ""
}

func windowsTaskFailed(result uint32) bool {
	switch windows.Handle(result) {
	case 0, windows.SCHED_S_TASK_READY, windows.SCHED_S_TASK_RUNNING, windows.SCHED_S_TASK_DISABLED,
		windows.SCHED_S_TASK_HAS_NOT_RUN, windows.SCHED_S_TASK_TERMINATED:
		return false
	default:
		return true
	}
}

func discoverWindowsBootWorker() (*serviceRegistration, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, fmt.Errorf("open Windows Services for discovery: %w", err)
	}
	defer windows.CloseServiceHandle(manager)

	name, err := windows.UTF16PtrFromString(bootWorkerServiceName)
	if err != nil {
		return nil, err
	}
	handle, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect the Dockpipe Windows boot worker: %w", err)
	}
	service := mgr.Service{Name: bootWorkerServiceName, Handle: handle}
	defer service.Close()

	config, err := service.Config()
	if err != nil {
		return nil, fmt.Errorf("read the Dockpipe Windows boot worker registration: %w", err)
	}
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(args) != 5 {
		return nil, errors.New("the Dockpipe Windows boot worker has an unrecognized command")
	}
	programFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return nil, fmt.Errorf("resolve the Dockpipe Windows boot worker installation: %w", err)
	}
	executable := filepath.Join(programFiles, "Dockpipe Worker", "dockpipe.exe")
	root := args[4]
	info, err := inspectBootWorkerConfig(config, executable, root)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, errors.New("the Dockpipe Windows boot worker has an unrecognized state directory")
	}

	row := &serviceRegistration{
		Name: bootWorkerServiceName, Role: "worker", Manager: "windows-service", StateDirectory: root,
		State: info.State, Status: "unknown", Detail: "Manage this boot worker in Windows Services.",
	}
	status, err := service.Query()
	if err != nil {
		return row, nil
	}
	switch {
	case config.StartType == windows.SERVICE_DISABLED:
		row.Status = "disabled"
	case status.State == svc.Running:
		row.Status = "running"
	case status.State == svc.Stopped && (status.Win32ExitCode != 0 || status.ServiceSpecificExitCode != 0):
		row.Status = "failed"
	case status.State == svc.Stopped:
		row.Status = "stopped"
	}
	return row, nil
}
