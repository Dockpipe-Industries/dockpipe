package filepublication

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileRenameInformation uses the native FILE_RENAME_INFORMATION layout.
// FileNameLength counts bytes and excludes the terminating UTF-16 NUL.
type fileRenameInformation struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [256]uint16
}

func renameNewAt(parent *os.File, source, destination string) error {
	objectName, err := windows.NewNTUnicodeString(source)
	if err != nil {
		return err
	}
	destinationName, err := windows.UTF16FromString(destination)
	if err != nil {
		return err
	}

	parentHandle := windows.Handle(parent.Fd())
	defer runtime.KeepAlive(parent)
	information := fileRenameInformation{
		RootDirectory:  parentHandle,
		FileNameLength: uint32((len(destinationName) - 1) * 2),
	}
	if len(destinationName) > len(information.FileName) {
		return windows.ERROR_FILENAME_EXCED_RANGE
	}
	copy(information.FileName[:], destinationName)

	attributes := windows.OBJECT_ATTRIBUTES{
		RootDirectory: parentHandle,
		ObjectName:    objectName,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	attributes.Length = uint32(unsafe.Sizeof(attributes))

	var handle windows.Handle
	var result windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.DELETE|windows.SYNCHRONIZE, &attributes, &result, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_OPEN_FOR_BACKUP_INTENT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return renameWindowsError(err)
	}
	defer windows.CloseHandle(handle)

	err = windows.NtSetInformationFile(handle, &result, (*byte)(unsafe.Pointer(&information)),
		uint32(unsafe.Sizeof(information)), windows.FileRenameInformation)
	return renameWindowsError(err)
}

func renameWindowsError(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}
