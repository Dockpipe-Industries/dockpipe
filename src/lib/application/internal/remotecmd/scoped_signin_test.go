package remotecmd

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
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

func TestScopedLockReportsUnconfirmedBrokerSignOut(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer broker.Close()
	identity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	brokerIdentity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(t.TempDir(), "scoped")
	config := scopedOperatorConfig{Identity: identity, BrokerKey: brokerIdentity.PublicKey, Endpoint: broker.URL}
	if err := remoteio.WritePrivate(filepath.Join(root, "scoped-operator.json"), config); err != nil {
		t.Fatal(err)
	}
	session := remoteio.ScopedSession{Token: strings.Repeat("a", 64)}
	if err := publishScopedSession(root, "", session); err != nil {
		t.Fatal(err)
	}

	err = runScopedSecurity(t.Context(), root, "lock")
	if err == nil || !strings.Contains(err.Error(), "this device is locked, but the broker did not confirm sign-out") {
		t.Fatalf("broker sign-out failure was not reported: %v", err)
	}
	if _, err := scopedOperatorClient(root); !errors.Is(err, remoteio.ErrOperatorLocked) {
		t.Fatalf("local scoped access remained unlocked: %v", err)
	}
}
