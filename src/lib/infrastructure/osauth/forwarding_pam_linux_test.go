package osauth

import (
	"os"
	"path/filepath"
	"testing"
)

func TestForwardingPAMRejectsUntrustedFiles(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "service")
	if err := os.WriteFile(path, []byte("test only"), 0600); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		if _, err := forwardingPAMFile(path); err == nil {
			t.Fatal("user-owned service accepted")
		}
	}

	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err := forwardingPAMFile(path); err == nil {
		t.Fatal("writable service accepted")
	}

	link := filepath.Join(directory, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{directory, link, filepath.Join(directory, "missing")} {
		if _, err := forwardingPAMFile(candidate); err == nil {
			t.Fatal("non-regular service accepted")
		}
	}
}
