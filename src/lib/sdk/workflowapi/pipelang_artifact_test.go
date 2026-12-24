// SPDX-License-Identifier: Apache-2.0
package workflowapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
)

func TestPipeLangArtifactResponses(t *testing.T) {
	consumer := os.Getenv("DOCKPIPE_ARTIFACT_CONSUMER")
	if consumer == "" {
		t.Skip("set DOCKPIPE_ARTIFACT_CONSUMER to the installed SDK ArtifactCases executable")
	}

	const chunkBytes = 256 << 10
	const envelopeBytes = 64 << 10
	chunk := RemoteArtifactChunk{
		Path:       "payload.bin",
		NextOffset: chunkBytes,
		Done:       true,
		Data:       make([]byte, chunkBytes),
	}
	body, err := json.Marshal(chunk)
	if err != nil {
		t.Fatal(err)
	}

	artifactBudget := envelopeBytes + base64.StdEncoding.EncodedLen(chunkBytes)
	for _, scenario := range []string{"default", "maximum", "over", "list"} {
		t.Run(scenario, func(t *testing.T) {
			operation := "read"
			expected := RemoteArtifactRequest{ID: "fixture", Path: chunk.Path}
			response := body
			switch scenario {
			case "maximum":
				expected.Limit = chunkBytes
			case "over":
				response = append(bytes.Clone(body), bytes.Repeat([]byte(" "), artifactBudget+1-len(body))...)
			case "list":
				operation = "list"
				expected.Path = ""
				response = append([]byte("[]"), bytes.Repeat([]byte(" "), envelopeBytes-1)...)
			}

			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/capabilities/dockpipe.run.artifacts."+operation {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}

				var request RemoteArtifactRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				} else if request != expected {
					t.Errorf("received %+v, want %+v", request, expected)
				}

				w.Header().Set("Content-Type", "application/json")
				w.Write(response)
			}))
			defer server.Close()

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			output, err := exec.CommandContext(ctx, consumer, server.URL, scenario).CombinedOutput()
			if err != nil {
				t.Fatalf("artifact consumer failed: %v\n%s", err, output)
			}
			if calls.Load() != 1 {
				t.Fatalf("expected one request, received %d", calls.Load())
			}
		})
	}
}
