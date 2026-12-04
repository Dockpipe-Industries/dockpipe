package workflowapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"testing"

	"dockpipe/src/lib/domain/workspacefiles"
)

func TestWorkspaceDownloadRejectsUnexpectedChunk(t *testing.T) {
	const path = "fixture.bin"
	expected := []byte("good")
	sum := sha256.Sum256(expected)
	revision := hex.EncodeToString(sum[:])
	stat := FileResult{Schema: workspacefiles.Schema, Path: path, Revision: revision, Metadata: &workspacefiles.FileMetadata{Size: len(expected)}}

	for _, fixture := range []struct {
		name       string
		nextOffset int
		content    []byte
		wantError  string
	}{
		{"invalid range", 3, expected, "workspace file chunk changed its identity or size"},
		{"invalid digest", 4, []byte("evil"), "workspace file failed its revision check"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			part := stat
			part.Range = &workspacefiles.ReadRange{Offset: 0, NextOffset: fixture.nextOffset, Done: true}
			part.Content = fixture.content
			read := func(string, int) (FileResult, error) { return part, nil }

			bytes, err := downloadWorkspaceFile(path, stat, read)
			var failure *APIError
			if bytes != nil || !errors.As(err, &failure) || failure.Status != http.StatusBadGateway || failure.Message != fixture.wantError {
				t.Fatalf("expected a rejected download with no partial bytes, got %q, %v", bytes, err)
			}
		})
	}
}
