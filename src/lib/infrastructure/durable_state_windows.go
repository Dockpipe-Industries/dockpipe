//go:build windows

package infrastructure

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FILE_ALL_ACCESS from the Windows SDK: standard rights, synchronization, and
// all nine file-specific access rights. x/sys/windows does not expose this mask.
const windowsFileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x01ff

// Create the protected DACL with the directory so concurrent callers can never
// observe a newly created directory with inherited, unprotected permissions.
func createPrivateDirectory(path string) error {
	userSID, err := currentWindowsUserSID()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(
		"O:" + userSID.String() + "D:P(A;OICI;FA;;;" + userSID.String() + ")(A;OICI;FA;;;SY)",
	)
	if err != nil {
		return err
	}
	attributes := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	}
	pathPointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if err := windows.CreateDirectory(pathPointer, &attributes); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}

// Elevated tokens can default new file ownership to Administrators. Set the
// current user owner and protected DACL during creation, before any bytes exist.
func createPrivateFile(path string, flags int) (*os.File, error) {
	if flags != os.O_WRONLY && flags != os.O_RDWR {
		return nil, errors.New("private file creation requires write-only or read/write access")
	}
	userSID, err := currentWindowsUserSID()
	if err != nil {
		return nil, err
	}
	descriptor, err := windows.SecurityDescriptorFromString(
		"O:" + userSID.String() + "D:P(A;;FA;;;" + userSID.String() + ")(A;;FA;;;SY)",
	)
	if err != nil {
		return nil, err
	}
	attributes := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	}
	pathPointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access := uint32(windows.GENERIC_WRITE)
	if flags == os.O_RDWR {
		access |= windows.GENERIC_READ
	}
	handle, err := windows.CreateFile(pathPointer, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		&attributes, windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func createPrivateTempFile(directory, pattern string) (*os.File, error) {
	for attempt := 0; attempt < 16; attempt++ {
		path, err := privateTemporaryPath(directory, pattern)
		if err != nil {
			return nil, err
		}
		file, err := createPrivateFile(path, os.O_RDWR)
		if os.IsExist(err) {
			continue
		}
		return file, err
	}
	return nil, errors.New("could not allocate a collision-free private temporary file")
}

func createPrivateTempDirectory(directory, pattern string) (string, error) {
	for attempt := 0; attempt < 16; attempt++ {
		path, err := privateTemporaryPath(directory, pattern)
		if err != nil {
			return "", err
		}
		if err := createPrivateDirectory(path); os.IsExist(err) {
			continue
		} else if err != nil {
			return "", err
		}
		return path, nil
	}
	return "", errors.New("could not allocate a collision-free private temporary directory")
}

func privateTemporaryPath(directory, pattern string) (string, error) {
	if strings.ContainsAny(pattern, `/\`) {
		return "", errors.New("private temporary name pattern contains a path separator")
	}
	if directory == "" {
		directory = os.TempDir()
	}
	prefix, suffix := pattern, ""
	if index := strings.LastIndexByte(pattern, '*'); index >= 0 {
		prefix, suffix = pattern[:index], pattern[index+1:]
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return filepath.Join(directory, prefix+hex.EncodeToString(random)+suffix), nil
}

// Metadata writers replace complete files atomically. Readers must permit that
// replacement while keeping their own handle to the original snapshot.
func OpenUnlinkedReadFile(path string) (*os.File, error) {
	pathPointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(pathPointer, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func durableFileIdentity(path string) (string, error) {
	info, err := durableWindowsFileInformation(path)
	if err != nil {
		return "", err
	}
	fileID := uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	return fmt.Sprintf("windows:%08x:%016x", info.VolumeSerialNumber, fileID), nil
}

func durableDeviceIdentity(path string) (string, error) {
	info, err := durableWindowsFileInformation(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("windows:%08x", info.VolumeSerialNumber), nil
}

func durableWindowsFileInformation(path string) (*windows.ByHandleFileInformation, error) {
	pathp, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(
		pathp,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errors.New("path is a Windows reparse point")
	}
	return &info, nil
}

func durableFileInfoIsLinkOrReparse(info os.FileInfo) bool {
	if info == nil || info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func makePrivatePath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if durableFileInfoIsLinkOrReparse(info) {
		return errors.New("private state path is a Windows reparse point")
	}
	if directory && !info.IsDir() {
		return errors.New("private state directory is not a directory")
	}
	if !directory && !info.Mode().IsRegular() {
		return errors.New("private state file is not a regular file")
	}
	userSID, err := currentWindowsUserSID()
	if err != nil {
		return err
	}
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	ownerSID, _, err := descriptor.Owner()
	if err != nil || ownerSID == nil || !ownerSID.Equals(userSID) {
		return errors.New("private state path is not owned by the current user")
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	inheritance := uint32(windows.NO_INHERITANCE)
	if directory {
		inheritance = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	entries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: windowsFileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_USER,
				TrusteeValue: windows.TrusteeValueFromSID(userSID),
			},
		},
		{
			AccessPermissions: windowsFileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(systemSID),
			},
		},
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		acl,
		nil,
	)
}

func validatePrivatePath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if durableFileInfoIsLinkOrReparse(info) {
		return errors.New("private state path is a Windows reparse point")
	}
	if directory && !info.IsDir() {
		return errors.New("private state directory is not a directory")
	}
	if !directory && !info.Mode().IsRegular() {
		return errors.New("private state file is not a regular file")
	}
	userSID, err := currentWindowsUserSID()
	if err != nil {
		return err
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	ownerSID, _, err := descriptor.Owner()
	if err != nil || ownerSID == nil || !ownerSID.Equals(userSID) {
		return errors.New("private state path is not owned by the current user")
	}
	control, _, err := descriptor.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("private state DACL is not protected")
	}
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil {
		return errors.New("private state path is missing its DACL")
	}

	// A LocalSystem process has the same SID as the system trustee. A
	// single grant to that SID protects state from all other principals.
	systemOwnsState := userSID.Equals(systemSID)
	if dacl.AceCount != 2 && !(systemOwnsState && dacl.AceCount == 1) {
		return errors.New("private state DACL must grant only the current user and Local System")
	}
	foundUser, foundSystem := false, false
	for index := uint32(0); index < uint32(dacl.AceCount); index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, index, &ace); err != nil {
			return err
		}
		// Windows can map a generic grant to the equivalent file-specific rights.
		fullControl := ace.Mask == windows.GENERIC_ALL || ace.Mask == windowsFileAllAccess
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !fullControl {
			return errors.New("private state DACL contains a non-full-control grant")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		switch {
		case sid.Equals(userSID):
			foundUser = true
		case sid.Equals(systemSID):
			foundSystem = true
		default:
			return errors.New("private state DACL grants an unexpected trustee")
		}
	}
	if !foundUser || (!systemOwnsState && !foundSystem) {
		return errors.New("private state DACL is missing the current user or Local System")
	}
	return nil
}

func currentWindowsUserSID() (*windows.SID, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return nil, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	return user.User.Sid.Copy()
}

func lockPrivateFile(file *os.File) error {
	overlapped := new(windows.Overlapped)
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, overlapped)
}

func unlockPrivateFile(file *os.File) {
	overlapped := new(windows.Overlapped)
	_ = windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, overlapped)
}

func replacePrivateFile(source, destination string) error {
	sourcep, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(sourcep, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("open private replacement: %w", err)
	}
	defer windows.CloseHandle(handle)
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(absolute)
	if err != nil {
		return err
	}
	// FILE_RENAME_INFO has a variable-length UTF-16 filename. POSIX semantics
	// retain existing readers' snapshots while publishing the replacement name.
	// MoveFileEx cannot replace a destination with an open reader, even when the
	// reader allows delete sharing.
	type renameInformation struct {
		Flags          uint32
		RootDirectory  windows.Handle
		FileNameLength uint32
		FileName       [1]uint16
	}
	var layout renameInformation
	nameBytes := (len(name) - 1) * 2
	buffer := make([]byte, int(unsafe.Offsetof(layout.FileName))+len(name)*2)
	information := (*renameInformation)(unsafe.Pointer(&buffer[0]))
	information.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	information.FileNameLength = uint32(nameBytes)
	copy(unsafe.Slice(&information.FileName[0], len(name)), name)
	if err := windows.SetFileInformationByHandle(handle, windows.FileRenameInfoEx, &buffer[0], uint32(len(buffer))); err != nil {
		return fmt.Errorf("replace private metadata: %w", err)
	}
	return nil
}

func syncPrivateDirectory(string) error {
	return nil
}

func sameDurablePath(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(left)
	rightAbs, rightErr := filepath.Abs(right)
	return leftErr == nil && rightErr == nil && strings.EqualFold(filepath.Clean(leftAbs), filepath.Clean(rightAbs))
}
