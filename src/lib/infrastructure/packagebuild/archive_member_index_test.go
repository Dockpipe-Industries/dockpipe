package packagebuild

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestArchiveMemberIndexPreservesFirstMatchAndFallsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.tar.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	archive := tar.NewWriter(compressed)
	largeBody := strings.Repeat("a", int(archiveMemberCacheBytes))

	for _, member := range []struct{ name, body string }{
		{"./config.yml", "first"},
		{"config.yml", "duplicate"},
		{"large.yml", largeBody},
		{"large.yml", "small duplicate"},
		{"import.yml", "on-demand content"},
	} {
		header := &tar.Header{Name: member.name, Mode: 0o644, Size: int64(len(member.body))}
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(member.body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, closer := range []interface{ Close() error }{archive, compressed, file} {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}

	index, err := IndexArchiveMembers(path, func(name string) bool { return name != "import.yml" })
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{"config.yml", "config.yml", "large.yml", "large.yml", "import.yml"}
	if !reflect.DeepEqual(index.Paths, expected) {
		t.Fatalf("paths: got %v, want %v", index.Paths, expected)
	}
	if len(index.files) != 1 || string(index.files["config.yml"]) != "first" {
		t.Fatal("index did not retain exactly the first regular config")
	}

	for _, entry := range []struct{ name, expected string }{
		{"config.yml", "first"},
		{"large.yml", largeBody},
		{"import.yml", "on-demand content"},
	} {
		body, err := index.ReadFile(entry.name)
		if err != nil || string(body) != entry.expected {
			t.Fatalf("read %s returned %d bytes, err %v", entry.name, len(body), err)
		}
	}
}
