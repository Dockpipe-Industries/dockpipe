package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestBrokerBackupPreservesDurableStateAndIssuerIdentity(t *testing.T) {
	root, archive, passphrase := newBrokerBackupFixture(t)
	issuer := NetworkOIDCConfig{
		Issuer:      "https://broker.example/dockpipe",
		ClientID:    "dockpipe",
		RedirectURI: "https://broker.example" + ScopedBuiltinOIDCCallbackPath,
	}
	if err := WritePrivate(filepath.Join(root, brokerBackupIssuerSettings), map[string]string{
		"issuer": issuer.Issuer, "client_id": issuer.ClientID,
	}); err != nil {
		t.Fatal(err)
	}
	provider, err := NewBuiltinOIDC(root, issuer)
	if err != nil {
		t.Fatal(err)
	}

	externalSecret := "broker-backup-fixture-secret-value"
	t.Setenv("PROVIDER_CLIENT_SECRET", externalSecret)
	records := map[string]any{
		"oidc.json": map[string]string{
			"issuer": "https://provider.example", "client_id": "broker",
			"redirect_uri": "https://broker.example" + ScopedOIDCCallbackPath, "client_secret_env": "PROVIDER_CLIENT_SECRET",
		},
		"feature-operations.json": map[string]any{"schema": contract.FeatureVersion, "records": map[string]any{}},
		"bundles/retained.json":   map[string]string{"fixture": "bundle"},
		"results/retained.json":   map[string]string{"fixture": "result"},
		"terminal-jobs/old.json":  map[string]string{"fixture": "immutable receipt"},
		"job-interruption-acknowledgement-retained.json": map[string]string{
			"fixture": "interruption acknowledgement",
		},
	}
	for name, data := range records {
		if err := WritePrivate(filepath.Join(root, filepath.FromSlash(name)), data); err != nil {
			t.Fatal(err)
		}
	}
	excluded := []string{"worker.json", "edge.json", "connection.json", "runtime-token.json", "oidc-signing-" + Hash("https://other.example") + ".json"}
	for _, name := range excluded {
		if err := WritePrivate(filepath.Join(root, name), map[string]string{"secret": externalSecret}); err != nil {
			t.Fatal(err)
		}
	}

	if err := BackupBrokerState(t.Context(), root, archive, passphrase); err != nil {
		t.Fatal(err)
	}
	assertBrokerBackupPermissions(t, archive, 0o600)
	encrypted, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"broker.json", "PROVIDER_CLIENT_SECRET", string(passphrase), strings.Repeat("a", 64)} {
		if bytes.Contains(encrypted, []byte(secret)) {
			t.Fatal("encrypted backup exposed private data")
		}
	}

	destination := filepath.Join(filepath.Dir(archive), "restored")
	if err := RestoreBrokerBackup(t.Context(), archive, destination, passphrase); err != nil {
		t.Fatal(err)
	}
	assertBrokerBackupPermissions(t, destination, 0o700)
	for name := range records {
		original, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(destination, filepath.FromSlash(name))
		restored, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(restored, original) || bytes.Contains(restored, []byte(externalSecret)) {
			t.Fatalf("invalid restored record %s: %v", name, err)
		}
		assertBrokerBackupPermissions(t, path, 0o600)
	}
	for _, name := range append(excluded, "setup.lock", "broker.lock") {
		if _, err := os.Lstat(filepath.Join(destination, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("backup restored independent or transient state %s: %v", name, err)
		}
	}

	originalBroker, err := readBrokerStateForStartup(filepath.Join(root, "broker.json"))
	if err != nil {
		t.Fatal(err)
	}
	restoredBroker, err := readBrokerStateForStartup(filepath.Join(destination, "broker.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(originalBroker.Pairings) == 0 || originalBroker.PairingUntil.IsZero() ||
		len(restoredBroker.Pairings) != 0 || !restoredBroker.PairingUntil.IsZero() ||
		restoredBroker.Identity.PublicKey != originalBroker.Identity.PublicKey ||
		restoredBroker.AdminHash != originalBroker.AdminHash ||
		restoredBroker.Nodes["paired"] != originalBroker.Nodes["paired"] {
		t.Fatal("backup did not preserve enrollment and identity with pairing closed")
	}
	restoredProvider, err := NewBuiltinOIDC(destination, issuer)
	if err != nil {
		t.Fatal(err)
	}
	if restoredProvider.public.KeyID != provider.public.KeyID {
		t.Fatal("restored issuer uses a different signing key")
	}
}

func TestBrokerBackupRejectsActiveBrokerAndExistingDestinations(t *testing.T) {
	root, archive, passphrase := newBrokerBackupFixture(t)
	unlock, err := Lock(filepath.Join(root, "broker.lock"))
	if err != nil {
		t.Fatal(err)
	}
	err = BackupBrokerState(t.Context(), root, archive, passphrase)
	unlock()
	if err == nil || !strings.Contains(err.Error(), "stop the local broker") {
		t.Fatalf("an active broker must prevent backup: %v", err)
	}
	assertBrokerBackupAbsent(t, archive)

	insideState := filepath.Join(root, "oidc.json")
	if err := BackupBrokerState(t.Context(), root, insideState, passphrase); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("backup must not publish over a broker state name: %v", err)
	}
	assertBrokerBackupAbsent(t, insideState)

	if err := BackupBrokerState(t.Context(), root, archive, passphrase); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := BackupBrokerState(t.Context(), root, archive, passphrase); !errors.Is(err, os.ErrExist) {
		t.Fatalf("archive re-export must preserve the existing file: %v", err)
	}
	after, err := os.ReadFile(archive)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("existing backup changed: %v", err)
	}
	destination := t.TempDir()
	if err := RestoreBrokerBackup(t.Context(), archive, destination, passphrase); !errors.Is(err, os.ErrExist) {
		t.Fatalf("restore must preserve even an empty existing directory: %v", err)
	}
}

func TestBrokerBackupAuthenticationFailureDoesNotPublish(t *testing.T) {
	root, archive, passphrase := newBrokerBackupFixture(t)
	if err := BackupBrokerState(t.Context(), root, archive, passphrase); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(filepath.Dir(archive), "restored")
	wrongPassphrase := []byte("incorrect fixture passphrase")
	if err := RestoreBrokerBackup(t.Context(), archive, destination, wrongPassphrase); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("restore accepted incorrect passphrase: %v", err)
	}
	assertBrokerBackupAbsent(t, destination)

	encrypted, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	encrypted[len(encrypted)-1] ^= 1
	if err := os.WriteFile(archive, encrypted, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBrokerBackup(t.Context(), archive, destination, passphrase); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("restore accepted modified ciphertext: %v", err)
	}
	assertBrokerBackupAbsent(t, destination)
	staging, err := filepath.Glob(filepath.Join(filepath.Dir(archive), ".dockpipe-restore-*"))
	if err != nil || len(staging) != 0 {
		t.Fatalf("authentication failure left restore data: %v, %v", staging, err)
	}
}

func TestBrokerBackupRejectsUnownedPathsAndDuplicateMembers(t *testing.T) {
	for _, name := range []string{"../operator.json", "/broker.json", "results/../broker.json", "results/other/more.json",
		"bundles\\a.json", "runtime-token.json", "bundles/abc.lock"} {
		record, err := appendBrokerBackupMember(nil, name, []byte("{}"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeBrokerBackup(record); err == nil {
			t.Fatalf("restore accepted unowned path %q", name)
		}
	}
	record, err := appendBrokerBackupMember(nil, "operator.json", []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeBrokerBackup(append(record, record...)); err == nil {
		t.Fatal("restore accepted duplicate record identities")
	}
}

func TestBrokerBackupAtomicPublicationRejectsAnExistingEmptyDirectory(t *testing.T) {
	if !BrokerBackupSupported() {
		t.Skip("local broker backup only runs on Linux and macOS")
	}
	dir := t.TempDir()
	for _, name := range []string{"staged", "destination"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()

	if err := publishBrokerBackup(parent, "staged", "destination"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("atomic publication overwrote an empty directory or returned the wrong error: %v", err)
	}
	assertBrokerBackupPermissions(t, filepath.Join(dir, "staged"), 0o700)
	assertBrokerBackupPermissions(t, filepath.Join(dir, "destination"), 0o700)
}

func TestBrokerBackupReportsPublishedDestinationWhenFinalSyncFails(t *testing.T) {
	root := t.TempDir()
	name := "restored"
	destination := filepath.Join(root, name)
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	parent, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}

	err = syncBrokerBackupPublication(parent, name)
	if err == nil || !strings.Contains(err.Error(), strconv.Quote(destination)) || !strings.Contains(err.Error(), "inspect the destination before retrying") {
		t.Fatalf("final sync failure did not identify the published destination: %v", err)
	}

	info, err := os.Stat(destination)
	if err != nil {
		t.Fatalf("final sync failure removed the published destination: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("published destination is no longer a directory: %s", destination)
	}
}

func TestBrokerBackupRejectsLinkedStateAndUnresolvedSigningIdentity(t *testing.T) {
	root, archive, passphrase := newBrokerBackupFixture(t)
	operator, err := os.ReadFile(filepath.Join(root, "operator.json"))
	if err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "external.json")
	if err := os.WriteFile(linked, operator, 0o600); err != nil {
		t.Fatal(err)
	}
	oidcConfig := filepath.Join(root, "oidc.json")
	if err := os.Symlink(linked, oidcConfig); err != nil {
		t.Fatal(err)
	}
	if err := BackupBrokerState(t.Context(), root, archive, passphrase); err == nil {
		t.Fatal("backup captured a symlink as broker state")
	}
	assertBrokerBackupAbsent(t, archive)
	if err := os.Remove(oidcConfig); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(filepath.Join(root, brokerBackupIssuerSettings), map[string]string{
		"issuer": "https://broker.example", "client_id": "dockpipe",
	}); err != nil {
		t.Fatal(err)
	}
	if err := BackupBrokerState(t.Context(), root, archive, passphrase); err == nil || !strings.Contains(err.Error(), "signing key") {
		t.Fatalf("backup did not flag missing signing identity: %v", err)
	}
	assertBrokerBackupAbsent(t, archive)
}

func newBrokerBackupFixture(t *testing.T) (string, string, []byte) {
	t.Helper()
	if !BrokerBackupSupported() {
		t.Skip("local broker backup only runs on Linux and macOS")
	}

	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "broker")
	token := strings.Repeat("a", 64)
	identity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	state := BrokerState{
		Schema:    contract.Version,
		Identity:  &identity,
		AdminHash: Hash(token),
		Nodes: map[string]Enrollment{
			"paired": {TokenHash: Hash("paired workers retain their enrollment")},
		},
		Jobs:         map[string]contract.Job{},
		Pairings:     map[string]PairingSession{"pending-code": {}},
		PairingUntil: time.Now().Add(time.Minute).UTC(),
	}
	if err := WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(filepath.Join(root, "operator.json"), map[string]string{
		"schema": contract.Version, "listen": "127.0.0.1:47831", "endpoint": "http://127.0.0.1:47831", "token": token,
	}); err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(parent, "broker.dockpipe-backup"), []byte("fixture backup passphrase")
}

func assertBrokerBackupAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup output should be absent: %v", err)
	}
}

func assertBrokerBackupPermissions(t *testing.T, path string, permissions os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != permissions {
		t.Fatalf("unexpected mode for %s: %v", path, info.Mode().Perm())
	}
}

func TestBrokerBackupRequiresDurableStateMaps(t *testing.T) {
	root, _, passphrase := newBrokerBackupFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := RestoreBrokerBackup(ctx, filepath.Join(root, "missing"), filepath.Join(root, "new"), passphrase); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled restore accessed source: %v", err)
	}

	token := strings.Repeat("a", 64)
	operator, err := os.ReadFile(filepath.Join(root, "operator.json"))
	if err != nil {
		t.Fatal(err)
	}
	state := map[string]any{"schema": contract.Version, "admin_hash": Hash(token), "jobs": map[string]any{}, "nodes": map[string]any{}}
	verify := func() error {
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		return validateBrokerBackupMembers([]brokerBackupMember{{name: "broker.json", data: data}, {name: "operator.json", data: operator}})
	}
	if err := verify(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"jobs", "nodes"} {
		delete(state, name)
		if err := verify(); err == nil {
			t.Fatalf("missing %s accepted", name)
		}
		state[name] = nil
		if err := verify(); err == nil {
			t.Fatalf("null %s accepted", name)
		}
		state[name] = map[string]any{}
	}
}

func TestBrokerBackupStagesCaseDistinctJobNames(t *testing.T) {
	if !BrokerBackupSupported() {
		t.Skip("local broker backup only runs on Linux and macOS")
	}
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "case-probe"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, probeErr := os.Stat(filepath.Join(directory, "CASE-PROBE"))
	if probeErr != nil && !errors.Is(probeErr, os.ErrNotExist) {
		t.Fatal(probeErr)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	members := []brokerBackupMember{
		{name: "terminal-jobs/RunA.json", data: []byte("1")},
		{name: "terminal-jobs/runa.json", data: []byte("2")},
	}
	err = stageBrokerBackup(t.Context(), root, members)
	if probeErr == nil {
		if !errors.Is(err, os.ErrExist) || !strings.Contains(err.Error(), "case-sensitive destination") {
			t.Fatalf("unexpected collision result: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range members {
		actual, err := root.ReadFile(member.name)
		if err != nil || !bytes.Equal(actual, member.data) {
			t.Fatalf("restore changed %s: %v", member.name, err)
		}
	}
}
