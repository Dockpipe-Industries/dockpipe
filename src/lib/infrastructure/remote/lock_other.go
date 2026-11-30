//go:build !linux && !darwin

package remote

import "errors"

func Lock(path string) (func(), error) {
	return nil, errors.New("remote nodes currently require Linux or macOS")
}

func lockPrivateBrokerFile(root, name string) (func(), error) {
	return nil, errors.New("private broker publication locking is unavailable on this platform")
}
