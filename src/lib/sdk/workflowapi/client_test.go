package workflowapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"dockpipe/src/lib/domain/workspacefiles"
)

type workflowTestTransport func(*http.Request) (*http.Response, error)

func (transport workflowTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestClientRequiresProtectedTransportBeforeSendingCredentials(t *testing.T) {
	for _, test := range []struct {
		baseURL string
		allowed bool
	}{
		{"http://runtime.example", false},
		{"http://192.0.2.1", false},
		{"http://localhost", false},
		{"ftp://127.0.0.1", false},
		{"http://127.0.0.1:8080", true},
		{"http://[::1]:8080", true},
		{"https://runtime.example", true},
	} {
		t.Run(test.baseURL, func(t *testing.T) {
			sent := false
			transport := workflowTestTransport(func(request *http.Request) (*http.Response, error) {
				sent = true
				if request.Header.Get("Authorization") != "Bearer test-credential" {
					t.Fatal("missing authorization on the protected request")
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			})
			client := NewClient(test.baseURL, "test-credential", &http.Client{Transport: transport})
			_, err := client.List(t.Context())
			if sent != test.allowed || (err == nil) != test.allowed {
				t.Fatalf("transport called = %v, want %v (error %v)", sent, test.allowed, err)
			}
		})
	}
}

func TestWorkspaceFileStatAndChunkSendRequiredSchema(t *testing.T) {
	var actions []string
	transport := workflowTestTransport(func(request *http.Request) (*http.Response, error) {
		defer request.Body.Close()

		var input FileRequest
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if err := input.Validate(); err != nil || input.Schema != workspacefiles.Schema {
			t.Fatalf("invalid workspace file request: %+v, %v", input, err)
		}
		actions = append(actions, input.Action)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	client := NewClient("http://127.0.0.1:8080", "test-credential", &http.Client{Transport: transport})
	if _, err := client.StatWorkspaceFile(t.Context(), "fixture.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ReadWorkspaceFileChunk(t.Context(), "fixture.txt", strings.Repeat("a", 64), 0); err != nil {
		t.Fatal(err)
	}
	if strings.Join(actions, ",") != "stat,read-chunk" {
		t.Fatalf("unexpected workspace file requests: %v", actions)
	}
}
