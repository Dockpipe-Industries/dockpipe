package remotecmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	remoteio "dockpipe/src/lib/infrastructure/remote"
)

func TestScopedLockSupersedesPendingPublication(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scoped")
	if err := remoteio.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	release, err := remoteio.LockScopedOperator(root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	revision, err := currentScopedRevision(root)
	if err != nil {
		t.Fatal(err)
	}
	session := remoteio.ScopedSession{Token: strings.Repeat("a", 64)}
	if err := publishScopedSession(root, revision, session); err != nil {
		t.Fatal(err)
	}
	if _, err := lockScopedSession(root); err != nil {
		t.Fatal(err)
	}
	if err := publishScopedSession(root, revision, session); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("expected superseded sign-in to stay locked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, scopedSessionFilename)); !os.IsNotExist(err) {
		t.Fatalf("session remains on disk: %v", err)
	}

	revision, err = currentScopedRevision(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishScopedSession(root, revision, session); err != nil {
		t.Fatalf("new sign-in cannot publish: %v", err)
	}
}
