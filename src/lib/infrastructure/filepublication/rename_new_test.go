//go:build linux || darwin || windows

package filepublication

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameNewAtPublishesExactlyOneDirectory(t *testing.T) {
	path := t.TempDir()
	parent, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()

	const destination = "publish"
	names := []string{"first", "second"}
	for _, name := range names {
		source := filepath.Join(path, name)
		if err := os.Mkdir(source, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, "payload"), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	start := make(chan struct{})
	results := make(chan renameResult, len(names))
	for _, name := range names {
		go func() {
			<-start
			results <- renameResult{name: name, err: RenameNewAt(parent, name, destination)}
		}()
	}
	close(start)

	var winner, loser string
	for range names {
		result := <-results
		switch {
		case result.err == nil && winner == "":
			winner = result.name
		case errors.Is(result.err, os.ErrExist) && loser == "":
			loser = result.name
		default:
			t.Errorf("unexpected publication result for %s: %v", result.name, result.err)
		}
	}
	if winner == "" || loser == "" {
		t.Fatalf("expected one publication and one collision, got %q and %q", winner, loser)
	}

	assertPayload(t, path, destination, winner)
	assertPayload(t, path, loser, loser)
	if _, err := os.Lstat(filepath.Join(path, winner)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published source must be gone: %v", err)
	}
}

type renameResult struct {
	name string
	err  error
}

func assertPayload(t *testing.T, root, directory, expected string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, directory, "payload"))
	if err != nil || string(data) != expected {
		t.Fatalf("read %s payload: got %q, want %q, error %v", directory, data, expected, err)
	}
}
