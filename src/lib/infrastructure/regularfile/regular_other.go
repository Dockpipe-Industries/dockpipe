//go:build !linux && !darwin && !windows

package regularfile

import (
	"errors"
	"os"
)

// Open fails on platforms without a supported regular-file check.
func Open(path string) (*os.File, error) {
	return nil, errors.New("secure regular files are unsupported on this platform")
}
