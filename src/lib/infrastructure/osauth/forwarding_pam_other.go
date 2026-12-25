//go:build !linux

package osauth

import (
	"context"
	"errors"
)

func ForwardingPAM() (func(context.Context) error, error) {
	return nil, errors.New("forwarding PAM step-up requires a Linux broker")
}
