//go:build !linux || (!amd64 && !arm64)

package browserrender

import (
	"context"
	"errors"
)

func StartEngine(context.Context, EngineConfig, ProxyDial) (Engine, error) {
	return nil, errors.New("isolated browser rendering requires Linux on amd64 or arm64")
}
