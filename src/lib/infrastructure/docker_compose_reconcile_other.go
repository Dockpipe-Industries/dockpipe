//go:build !linux

package infrastructure

import (
	"context"
	"errors"

	"dockpipe/src/lib/model/managedenvironment"
)

func ReconcileCompose(context.Context, managedenvironment.ComposeProject, string, string, map[string]string) error {
	return errors.New("Compose reconciliation requires a Linux worker")
}
