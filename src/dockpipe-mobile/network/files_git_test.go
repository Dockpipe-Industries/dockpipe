package network

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"dockpipe/src/lib/infrastructure/workspacefiles"
)

func TestMobileFilePreviewValidatesTextAndRevision(t *testing.T) {
	const filePath = "folder/report.txt"
	maximum := bytes.Repeat([]byte("a"), workspacefiles.MaxFileBytes)
	for _, test := range []struct {
		name        string
		content     []byte
		path        string
		badRevision bool
		want        string
		wantBOM     bool
		wantCRLF    bool
		wantMixed   bool
		wantError   bool
	}{
		{name: "empty text", path: filePath},
		{name: "UTF-8 BOM and line endings", path: filePath, content: []byte("\ufeffreport\r\n"), want: "report\r\n", wantBOM: true, wantCRLF: true},
		{name: "mixed line endings", path: filePath, content: []byte("one\n two\r\n"), want: "one\n two\r\n", wantCRLF: true, wantMixed: true},
		{name: "maximum preview", path: filePath, content: maximum, want: string(maximum)},
		{name: "oversized preview", path: filePath, content: bytes.Repeat([]byte("a"), workspacefiles.MaxFileBytes+1), wantError: true},
		{name: "binary preview", path: filePath, content: []byte("embed\x00ded"), wantError: true},
		{name: "invalid UTF-8", path: filePath, content: []byte{0xff}, wantError: true},
		{name: "unexpected path", path: "another.txt", wantError: true},
		{name: "invalid revision", path: filePath, badRevision: true, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			digest := sha256.Sum256(test.content)
			revision := hex.EncodeToString(digest[:])
			if test.badRevision {
				revision = ""
			}

			view, err := mobileFileText(filePath, workspacefiles.Result{
				Schema: workspacefiles.Schema, Path: test.path, Content: test.content, Revision: revision,
			})
			if (err != nil) != test.wantError {
				t.Fatalf("preview error = %v, want error %t", err, test.wantError)
			}
			if view.Text != test.want {
				t.Fatalf("preview has %d bytes, want %d bytes with the expected content", len(view.Text), len(test.want))
			}
			if !test.wantError && (view.BOM != test.wantBOM || view.CRLF != test.wantCRLF ||
				view.MixedEOL != test.wantMixed || view.Revision != revision) {
				t.Fatalf("preview returned unexpected encoding or revision metadata")
			}
		})
	}
}
