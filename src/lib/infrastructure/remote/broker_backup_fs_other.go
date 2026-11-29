//go:build !linux && !darwin

package remote

import "os"

func openBrokerBackupInput(string) (*os.File, error) {
	return nil, errBrokerBackupPlatform
}

func publishBrokerBackupPath(*os.File, string, string) error {
	return errBrokerBackupPlatform
}
