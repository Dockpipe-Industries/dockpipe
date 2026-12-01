//go:build !windows

package remotecmd

import "errors"

func runBootWorkerService(string) error {
	return errors.New("remote worker-service requires Windows Service Control Manager")
}

func describeBootWorkerService(string) (*serviceInfo, error) {
	return nil, nil
}
