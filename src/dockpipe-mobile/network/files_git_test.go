package network

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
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

func TestMobileFileSaveReportsOnlyConfirmedRevisionConflict(t *testing.T) {
	target := contract.FeatureTarget{
		Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation"),
	}

	for _, test := range []struct {
		name         string
		failure      string
		wantConflict bool
	}{
		{name: "stale revision", failure: workspacefiles.ErrChanged.Error(), wantConflict: true},
		{name: "other rejection", failure: "the file is read only"},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
				var input contract.FeatureRequest
				if request.URL.Path != "/v1/features-write-submit" || json.NewDecoder(request.Body).Decode(&input) != nil ||
					input.Target != target || input.Action != "files.write" || input.Root != "workspace" {
					t.Fatalf("unexpected file save request %s %+v", request.URL.Path, input)
				}

				payload, err := json.Marshal(contract.FeatureOperation{
					Request: input,
					Status:  "failure",
					Result:  &contract.FeatureResult{Status: "failure", Error: test.failure},
				})
				if err != nil {
					t.Fatal(err)
				}

				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
			})
			session := &Session{client: &remote.Client{
				Endpoint: "https://broker.example",
				HTTP:     &http.Client{Transport: transport},
			}}
			view, err := session.LoadView(t.Context(), MobileViewRequest{
				View: "file-save", Target: target, Root: "workspace", Path: "report.txt",
				Revision: remote.Hash("original"), Text: "draft",
			})
			if err == nil || view.RevisionConflict != test.wantConflict || view.Revision != "" {
				t.Fatalf("file save returned %+v, error %v, want conflict %t", view, err, test.wantConflict)
			}
		})
	}
}
