package mcpbundle

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mcpmodel "dockpipe/src/lib/model/mcp"
)

func fixture(t *testing.T, extra string, change func(map[string]any)) (string, string) {
	t.Helper()
	document := map[string]any{"manifest_version": "0.3", "name": "neutral-fixture", "version": "1.2.3", "description": "Test fixture", "author": map[string]any{"name": "Test"}, "compatibility": map[string]any{"platforms": []string{"linux"}}, "server": map[string]any{"type": "binary", "entry_point": "bin/server", "mcp_config": map[string]any{"command": "${__dirname}/bin/server", "args": []string{"--stdio"}}}}
	if change != nil {
		change(document)
	}
	filename := filepath.Join(t.TempDir(), "fixture.mcpb")
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	bundle := zip.NewWriter(f)
	metadata, _ := json.Marshal(document)
	entry, _ := bundle.Create("manifest.json")
	entry.Write(metadata)
	native := make([]byte, 64)
	copy(native, []byte{0x7f, 'E', 'L', 'F', 2, 1})
	native[18] = 62
	entry, _ = bundle.Create("bin/server")
	entry.Write(native)
	if extra != "" {
		entry, err = bundle.Create(extra)
		if err != nil {
			t.Fatal(err)
		}
		entry.Write([]byte("extra"))
	}
	if err := bundle.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	data, _ := os.ReadFile(filename)
	sum := sha256.Sum256(data)
	return filename, hex.EncodeToString(sum[:])
}
func TestInspectBinaryAndRejectUnsafeContracts(t *testing.T) {
	file, sum := fixture(t, "", nil)
	result, err := Inspect(context.Background(), file, sum, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if result.Name != "neutral-fixture" || result.EntryPoint != "bin/server" || result.Executed || len(result.Arguments) != 1 || result.Arguments[0] != "--stdio" {
		t.Fatalf("incorrect inspection: %+v", result)
	}
	for _, name := range []string{"../outside", "/absolute", "bin\\escape", "bin/CON.txt", "BIN/SERVER", "bin/server/child", "bin/trailing.", "manifest.json"} {
		t.Run(name, func(t *testing.T) {
			file, sum := fixture(t, name, nil)
			if _, err := Inspect(context.Background(), file, sum, "linux", "amd64"); err == nil {
				t.Fatal("unsafe member accepted")
			}
		})
	}
	for _, target := range []struct{ platform, arch string }{{"linux", "arm64"}, {"darwin", "amd64"}, {"win32", "amd64"}} {
		if _, err := Inspect(context.Background(), file, sum, target.platform, target.arch); err == nil {
			t.Fatal("wrong target accepted")
		}
	}
	if _, err := Inspect(context.Background(), file, "0000000000000000000000000000000000000000000000000000000000000000", "linux", "amd64"); err == nil {
		t.Fatal("wrong digest accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Inspect(ctx, file, sum, "linux", "amd64"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}
func TestUnsupportedLaunchConfiguration(t *testing.T) {
	changes := []func(map[string]any){
		func(m map[string]any) { m["user_config"] = map[string]any{"token": map[string]any{"type": "string"}} },
		func(m map[string]any) { m["server"].(map[string]any)["type"] = "node" },
		func(m map[string]any) {
			m["server"].(map[string]any)["mcp_config"].(map[string]any)["env"] = map[string]string{"TOKEN": "secret"}
		},
		func(m map[string]any) {
			m["server"].(map[string]any)["mcp_config"].(map[string]any)["command"] = "external"
		},
		func(m map[string]any) {
			m["server"].(map[string]any)["mcp_config"].(map[string]any)["args"] = []string{"${user_config.workspace}"}
		},
	}
	for i, change := range changes {
		file, sum := fixture(t, "", change)
		if _, err := Inspect(context.Background(), file, sum, "linux", "amd64"); err == nil {
			t.Fatalf("unsupported configuration %d accepted", i)
		}
	}
}

func TestArchiveSnapshotRejectsGrowthWithinDeclaredReadBudget(t *testing.T) {
	// Model a file with a 64-byte Stat result that grows while its content is
	// read. Only 65 bytes may be consumed, even if the reader keeps producing.
	source := strings.NewReader(strings.Repeat("x", 4096))
	var snapshot bytes.Buffer
	if _, err := copyArchiveSnapshot(context.Background(), &snapshot, source, 64); err == nil {
		t.Fatal("growing archive accepted")
	}
	if consumed := source.Size() - int64(source.Len()); consumed != 65 {
		t.Fatalf("hash read exceeded declared size plus one: %d", consumed)
	}
	if _, err := copyArchiveSnapshot(context.Background(), &snapshot, strings.NewReader("short"), 64); err == nil {
		t.Fatal("shrinking archive accepted")
	}
	content := []byte("stable archive")
	snapshot.Reset()
	actual, err := copyArchiveSnapshot(context.Background(), &snapshot, bytes.NewReader(content), int64(len(content)))
	expected := sha256.Sum256(content)
	if err != nil || actual != hex.EncodeToString(expected[:]) || !bytes.Equal(snapshot.Bytes(), content) {
		t.Fatalf("snapshot content and digest must agree with the original: %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := copyArchiveSnapshot(cancelled, &snapshot, bytes.NewReader(content), int64(len(content))); !errors.Is(err, context.Canceled) {
		t.Fatalf("snapshot copy did not report cancellation: %v", err)
	}
}

func TestInspectReadsTheVerifiedSnapshotAfterClosingSource(t *testing.T) {
	filename, digest := fixture(t, "", nil)
	source, err := os.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()

	snapshot, err := os.Create(filepath.Join(t.TempDir(), "snapshot.mcpb"))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()

	bundle, err := openArchiveSnapshot(context.Background(), snapshot, source, digest)
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}

	result, err := inspectArchive(context.Background(), bundle, digest, "linux", "amd64", Bindings{})
	if err != nil {
		t.Fatal(err)
	}
	if result.SHA256 != digest || result.Name != "neutral-fixture" {
		t.Fatalf("inspection did not describe the verified snapshot: %+v", result)
	}
}

func TestWorkspaceInspectionRequiresRegularArchive(t *testing.T) {
	filename, digest := fixture(t, "", nil)
	workspace := filepath.Dir(filename)
	request := mcpmodel.BundleInspectRequest{
		Path: filepath.Base(filename), SHA256: digest, Platform: "linux", Architecture: "amd64",
	}
	if _, err := InspectWorkspace(t.Context(), workspace, request); err != nil {
		t.Fatalf("regular archive failed inspection: %v", err)
	}

	if err := os.Symlink(request.Path, filepath.Join(workspace, "local-alias.mcpb")); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	request.Path = "local-alias.mcpb"
	if _, err := InspectWorkspace(t.Context(), workspace, request); err == nil {
		t.Fatal("archive must be a regular file")
	}
}

func TestArchiveSnapshotReportsScratchWriteError(t *testing.T) {
	filename, err := os.CreateTemp(t.TempDir(), "snapshot")
	if err != nil {
		t.Fatal(err)
	}
	if err := filename.Close(); err != nil {
		t.Fatal(err)
	}

	const content = "archive"
	_, err = copyArchiveSnapshot(t.Context(), filename, strings.NewReader(content), int64(len(content)))
	if !errors.Is(err, os.ErrClosed) || !strings.Contains(err.Error(), "write MCPB scratch snapshot") {
		t.Fatalf("expected scratch write diagnostic and cause, got %v", err)
	}
}
