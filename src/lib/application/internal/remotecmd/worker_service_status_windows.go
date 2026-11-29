//go:build windows

package remotecmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func describeBootWorkerService(root string) (*serviceInfo, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, fmt.Errorf("open the local Windows service manager: %w", err)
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
		return nil, fmt.Errorf("open Dockpipe Worker for inspection: %w", err)
	}
	service := mgr.Service{Name: bootWorkerServiceName, Handle: handle}
	defer service.Close()

	config, err := service.Config()
	if err != nil {
		return nil, fmt.Errorf("read Dockpipe Worker registration: %w", err)
	}
	programFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return nil, fmt.Errorf("locate Windows Program Files: %w", err)
	}
	executable := filepath.Join(programFiles, "Dockpipe Worker", "dockpipe.exe")
	info, err := inspectBootWorkerConfig(config, executable, root)
	if err != nil || info == nil {
		return info, err
	}

	status, err := service.Query()
	if err != nil {
		return nil, fmt.Errorf("read Dockpipe Worker status: %w", err)
	}
	switch status.State {
	case svc.Running:
		info.Status = "running"
	case svc.Stopped:
		info.Status = "stopped"
	default:
		info.Status = "pending"
	}
	return info, nil
}

func inspectBootWorkerConfig(config mgr.Config, executable, root string) (*serviceInfo, error) {
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(args) != 5 || args[1] != "remote" || args[2] != "worker-service" ||
		args[3] != "--state" || !filepath.IsAbs(args[4]) || strings.Contains(args[4], "%") {
		return nil, errors.New("Dockpipe Worker has an unrecognized Windows service command")
	}
	if !sameWorkerState(root, args[4]) {
		return nil, nil
	}

	info := &serviceInfo{State: "current", Manager: "windows-service"}
	if config.ServiceType != windows.SERVICE_WIN32_OWN_PROCESS || config.StartType != windows.SERVICE_AUTO_START ||
		!filepath.IsAbs(args[0]) || !strings.EqualFold(filepath.Clean(args[0]), executable) {
		info.State = "unavailable"
	}
	return info, nil
}

func sameWorkerState(root, registered string) bool {
	if strings.EqualFold(filepath.Clean(root), filepath.Clean(registered)) {
		return true
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		return false
	}
	registeredInfo, err := os.Stat(registered)
	return err == nil && os.SameFile(rootInfo, registeredInfo)
}
