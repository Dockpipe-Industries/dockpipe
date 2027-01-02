package application

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dockpipe/src/lib/infrastructure/engineversion"
)

func TestStandaloneLaunch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}

	root := t.TempDir()
	config := filepath.Join(root, "project with spaces")
	if err := os.WriteFile(config, []byte("input"), 0600); err != nil {
		t.Fatal(err)
	}

	executable := "#!/bin/sh\n[ \"$1\" = inspect ] && cat \"$2\" > \"$2.output\"\n"
	manifest := fmt.Sprintf(`kind: workflow
name: sample
standalone:
  schema: 1
  executable: assets/viewer
  sha256: "%x"
  entries:
    cli:
      surface: qt-results-v1
      args: [inspect]
      permissions: [host-exec, read-report]
`, sha256.Sum256([]byte(executable)))
	archive := filepath.Join(root, "sample.tar.gz")
	writeArchive := func(metadata string) {
		t.Helper()
		file, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}

		gz := gzip.NewWriter(file)
		writer := tar.NewWriter(gz)

		for path, body := range map[string]string{"package.yml": metadata, "assets/viewer": executable} {
			header := tar.Header{Name: "workflows/sample/" + path, Size: int64(len(body)), Mode: 0644}
			if err := writer.WriteHeader(&header); err != nil {
				t.Fatal(err)
			}

			if _, err := writer.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}

		for _, err := range []error{writer.Close(), gz.Close(), file.Close()} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	previous := engineversion.Current()
	t.Cleanup(func() { engineversion.Configure(previous) })
	engineversion.Configure("1.0.0")
	writeArchive("min_dockpipe_version: 2.0.0\n" + manifest)
	if _, err := standaloneManifest(archive, "sample"); err == nil {
		t.Fatal("accepted a package requiring a newer engine")
	}

	writeArchive(strings.Replace(manifest, "surface: qt-results-v1", "", 1))
	described, err := standaloneManifest(archive, "sample")
	if err != nil {
		t.Fatal(err)
	}

	if described.Standalone.Entries["cli"].Surface != "cli" {
		t.Fatal("missing default surface")
	}

	grants := []string{"host-exec", "read-report"}

	for _, test := range []struct {
		metadata string
		allow    []string
		want     string
	}{
		{"name: sample\nkind: workflow", grants, "does not declare"},
		{manifest, grants[:1], "requires --allow"},
		{strings.Replace(manifest, "qt-results-v1", "invalid", 1), grants, "unsupported standalone surface"},
		{strings.Replace(manifest, "assets/viewer", "assets/../viewer", 1), grants, "standalone.executable"},
		{strings.Replace(manifest, "schema: 1", "schema: 2", 1), grants, "schema 1"},
		{strings.Replace(manifest, "host-exec", "other", 1), grants, "host-exec"},
		{strings.Replace(manifest, fmt.Sprintf("%x", sha256.Sum256([]byte(executable))), strings.Repeat("0", 64), 1), grants, "digest mismatch"},
	} {
		writeArchive(test.metadata)
		err := launchStandalone(archive, "sample", "cli", config, test.allow, false)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("expected %s, got %v", test.want, err)
		}
	}

	if _, err := os.Stat(config + ".output"); !os.IsNotExist(err) {
		t.Fatal("unexpected launch")
	}

	writeArchive(manifest)
	if err := launchStandalone(archive, "sample", "cli", config, grants, false); err != nil {
		t.Fatal(err)
	}

	output, err := os.ReadFile(config + ".output")
	if err != nil || string(output) != "input" {
		t.Fatalf("config delivery: %q %v", output, err)
	}
}
