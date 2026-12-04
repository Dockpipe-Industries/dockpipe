package infrastructure

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScopedGitSessionRecordPaths(t *testing.T) {
	repo := t.TempDir()
	id := strings.Repeat("a", 129)
	metadata := filepath.Join(repo, DockpipeDirRel, "sessions", id)
	workspace := filepath.Join(metadata, "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}

	record := GitSession{SessionID: id, Storage: GitSessionStorage{Mode: "managed", Workspace: workspace}}
	for _, explicitMetadata := range []string{"", filepath.Join(repo, "explicit")} {
		record.Storage.Metadata = explicitMetadata
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(metadata, "session.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}

		wantMetadata := metadata
		if explicitMetadata != "" {
			wantMetadata = explicitMetadata
		}
		for _, root := range []string{repo, workspace} {
			for _, selector := range []string{"", id} {
				sessions, err := ScopedGitSessions(t.Context(), root, selector)
				if err != nil {
					t.Fatal(err)
				}
				if len(sessions) != 1 || sessions[0].SessionID != id {
					t.Fatalf("root %q selector %q: found %d matching records", root, selector, len(sessions))
				}
				storage := sessions[0].Storage
				if storage.Metadata != wantMetadata || storage.EventLog != filepath.Join(wantMetadata, "events.jsonl") {
					t.Fatalf("root %q selector %q: unexpected derived storage %+v", root, selector, storage)
				}
			}
		}
	}
}
