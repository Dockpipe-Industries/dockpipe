//go:build !windows

package remotecmd

import (
	"context"
	"errors"
	"path/filepath"

	remoteio "dockpipe/src/lib/infrastructure/remote"
)

var errWindowsServiceTaskUnavailable = errors.New("remote service task requires Windows")

func prepareWindowsServiceTask(context.Context, string, []string, string) (string, error) {
	return "", errWindowsServiceTaskUnavailable
}

func readWindowsServiceTask(context.Context, string, string) (bool, bool, error) {
	return false, false, errWindowsServiceTaskUnavailable
}

func activateWindowsServiceTask(context.Context, string, string, bool) error {
	return errWindowsServiceTaskUnavailable
}

func updateWindowsWorkerTask(context.Context, string, string, bool, func() error) (bool, error) {
	return false, errWindowsServiceTaskUnavailable
}

func lockService(root string) (func(), error) {
	return remoteio.Lock(filepath.Join(root, "service.lock"))
}

func uninstallWindowsServiceTask(context.Context, serviceDefinition) error {
	return errWindowsServiceTaskUnavailable
}

func discoverWindowsServices(context.Context) ([]serviceRegistration, []string) {
	return nil, []string{errWindowsServiceTaskUnavailable.Error()}
}

func enableWindowsServiceTask(context.Context, serviceDefinition) error {
	return errWindowsServiceTaskUnavailable
}
