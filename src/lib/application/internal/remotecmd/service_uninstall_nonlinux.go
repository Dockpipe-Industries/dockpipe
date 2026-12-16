//go:build !linux

package remotecmd

import (
	"context"
	"errors"
)

func disableSystemdService(context.Context, serviceDefinition) error {
	return errors.New("systemd services require Linux")
}
