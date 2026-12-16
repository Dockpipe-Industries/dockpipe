package remotecmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

func TestDesktopReadinessUsesOnlySelectedWorkerState(t *testing.T) {
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	root := privateConnectionDirectory(t)
	worker := contract.WorkerConfig{
		Schema:   contract.Version,
		Node:     "selected-worker",
		Endpoint: "https://broker.example",
		Token:    "legacy-private-worker-token",
	}
	permissions := remoteio.DesktopPermissions{
		Schema:   contract.DesktopVersion,
		Provider: desktopTestIntent().Provider,
		View:     true,
		Input:    true,
	}
	writeConnectionFixture(t, root, "worker.json", worker)
	writeConnectionFixture(t, root, "desktop.json", permissions)

	readState := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	originalWorker := readState("worker.json")
	originalGrants := readState("desktop.json")

	output, err := os.CreateTemp(t.TempDir(), "readiness")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	previous := os.Stdout
	os.Stdout = output
	defer func() { os.Stdout = previous }()

	if err := Run([]string{"desktop-readiness", "--state", root, "--auth", "never"}, nil); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(worker.Token)) {
		t.Fatal("desktop readiness exposed a worker credential")
	}

	var status remoteio.DesktopReadiness
	if err := remoteio.Decode(data, &status); err != nil {
		t.Fatal(err)
	}
	if status.Verified || status.ViewReady || status.InputReady || !status.ViewGranted || !status.InputGranted ||
		status.Node != worker.Node || status.Endpoint != worker.Endpoint || status.ProviderArtifact != permissions.Provider.Artifact || status.Detail == "" {
		t.Fatalf("legacy profile did not retain its unverified local grants: %+v", status)
	}

	if !bytes.Equal(originalWorker, readState("worker.json")) || !bytes.Equal(originalGrants, readState("desktop.json")) {
		t.Fatal("desktop readiness modified worker pairing or permissions")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 2 {
		t.Fatal("desktop readiness created additional state", err)
	}
}
