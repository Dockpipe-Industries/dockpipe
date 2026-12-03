//go:build !linux && !darwin

package filepublication

import "os"

func renameNewAt(*os.File, string, string) error {
	return ErrRenameNewUnsupported
}
