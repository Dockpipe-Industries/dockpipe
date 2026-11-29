//go:build windows && (amd64 || arm64)

package osauth

import (
	"errors"
	"fmt"
	"path/filepath"

	"golang.org/x/sys/windows"
)

const windowsHelloMinimumBuild = 22000

func securityDirectory() (string, error) {
	if windows.RtlGetVersion().BuildNumber < windowsHelloMinimumBuild {
		return "", errors.New("local remote access security requires Windows 11")
	}

	localAppData, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT_PATH)
	if err != nil {
		return "", fmt.Errorf("find Windows local application data: %w", err)
	}

	if !filepath.IsAbs(localAppData) || len(filepath.VolumeName(localAppData)) != 2 {
		return "", errors.New("Windows local application data must be on a local drive")
	}

	driveRoot, err := windows.UTF16PtrFromString(filepath.VolumeName(localAppData) + `\`)
	if err != nil || windows.GetDriveType(driveRoot) != windows.DRIVE_FIXED {
		return "", errors.New("Windows local application data must be on a fixed drive")
	}

	return filepath.Join(localAppData, "Dockpipe", "security"), nil
}
