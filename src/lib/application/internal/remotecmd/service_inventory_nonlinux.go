//go:build !linux

package remotecmd

import (
	"context"
	"errors"
)

func discoverLinuxServices(context.Context) ([]serviceRegistration, []string) {
	return nil, nil
}

func prepareLinuxRegistration(context.Context, string, string, string) (serviceDefinition, error) {
	return serviceDefinition{}, errors.New("Linux service management is unavailable on this platform")
}

func enableLinuxService(context.Context, serviceDefinition) error {
	return errors.New("Linux service management is unavailable on this platform")
}

func matchesLinuxRegistration(serviceDefinition, []byte) bool {
	return false
}
