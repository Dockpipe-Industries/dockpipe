package application

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func workflowHostEnvironment() (map[string]string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	root, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return nil, err
	}

	return map[string]string{
		"PATH": strings.Join([]string{system, root,
			filepath.Join(system, "WindowsPowerShell", "v1.0")}, string(os.PathListSeparator)),
		"SystemRoot": root,
		"WINDIR":     root,
	}, nil
}
