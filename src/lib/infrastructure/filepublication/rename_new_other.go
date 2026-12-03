//go:build !linux && !darwin && !windows

package filepublication

import "os"

func renameNewAt(*os.File, string, string) error {
	return ErrRenameNewUnsupported
}
