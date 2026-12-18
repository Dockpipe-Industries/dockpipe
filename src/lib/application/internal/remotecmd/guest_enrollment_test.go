package remotecmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestPreparePersistentGuest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "remote")
	if err := remoteio.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	broker, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}

	grant := contract.GuestGrantReceipt{
		ID: strings.Repeat("b", 64), BrokerKey: broker.PublicKey,
		Host: "host", Run: "ci", Guests: 1, PersistentNode: "ci-builder",
		ExpiresAt: time.Now().Add(time.Minute),
	}
	path := filepath.Join(root, "request.json")
	prepare := func(node string) (contract.GuestEnrollmentRequest, error) {
		t.Helper()
		input := map[string]any{"endpoint": "http://127.0.0.1:47831", "node": node, "grant": grant}
		if err := remoteio.WritePrivate(path, input); err != nil {
			t.Fatal(err)
		}

		var output bytes.Buffer
		var claim contract.GuestEnrollmentRequest
		if err := prepareGuest(root, path, &output); err != nil {
			return claim, err
		}
		if err := json.Unmarshal(output.Bytes(), &claim); err != nil {
			t.Fatal(err)
		}
		return claim, nil
	}

	if _, err := prepare("ci-other"); err == nil {
		t.Fatal("wrong guest allowed to prepare persistent claim")
	}
	if _, err := os.Stat(filepath.Join(root, "worker.json")); !os.IsNotExist(err) {
		t.Fatal("invalid preparation created worker state")
	}

	claim, err := prepare(grant.PersistentNode)
	if err != nil || !claim.Persistent || !remoteidentity.Verify(claim.PublicKey, claim.ProofMessage(broker.PublicKey), claim.Proof) {
		t.Fatalf("missing signed persistent claim: %v", err)
	}
	retry, err := prepare(grant.PersistentNode)
	if err != nil || retry.GuestEnrollment != claim.GuestEnrollment {
		t.Fatalf("identity changed on retry: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "monitoring.json")); !os.IsNotExist(err) {
		t.Fatal("guest preparation enabled monitoring")
	}
}
