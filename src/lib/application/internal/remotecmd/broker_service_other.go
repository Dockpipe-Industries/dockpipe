//go:build !windows

package remotecmd

import "errors"

func runBootBrokerService(string) error {
	return errors.New("remote broker-service requires Windows Service Control Manager")
}
