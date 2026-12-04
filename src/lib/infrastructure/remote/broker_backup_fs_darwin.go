package remote

import (
	"os"

	"dockpipe/src/lib/infrastructure/filepublication"
)

func publishBrokerBackupPath(parent *os.File, source, destination string) error {
	return filepublication.RenameNewAt(parent, source, destination)
}
