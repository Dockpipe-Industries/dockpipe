//go:build !unix

package infrastructure

import "os"

func openScopedSessionInventory(root *os.Root, name string) (*os.File, error) {
	directory, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()

	return directory.Open(".")
}

func openScopedSessionRecord(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
