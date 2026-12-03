//go:build linux || darwin || windows

package application

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func startWorkflowMCPTestServer(t *testing.T, parent context.Context, args ...string) (string, func()) {
	t.Helper()

	ctx, cancel := context.WithCancel(parent)
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := serveWorkflowMCP(ctx, args, writer)
		_ = writer.CloseWithError(err)
		done <- err
	}()
	shutdown := sync.OnceFunc(func() {
		cancel()
		_ = reader.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(shutdown)

	address, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatalf("read server address: %v", err)
	}
	return strings.TrimSpace(address), shutdown
}

type workflowMCPTransport struct {
	token string
}

func (transport workflowMCPTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	authorized := request.Clone(request.Context())
	authorized.Header.Set("Authorization", "Bearer "+transport.token)
	return http.DefaultTransport.RoundTrip(authorized)
}

func connectWorkflowMCP(t *testing.T, ctx context.Context, baseURL, token string) *mcp.ClientSession {
	t.Helper()

	client := mcp.NewClient(&mcp.Implementation{Name: "workflow-integration", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             baseURL + "/mcp",
		HTTPClient:           &http.Client{Transport: workflowMCPTransport{token: token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func callWorkflowMCP[Output any](t *testing.T, ctx context.Context, session *mcp.ClientSession, name string, input any) Output {
	t.Helper()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("%s returned an error: %+v", name, result.Content)
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var output Output
	if err := json.Unmarshal(encoded, &output); err != nil {
		t.Fatal(err)
	}
	return output
}

func requireWorkflowHTTPStatus(t *testing.T, err error, status int) {
	t.Helper()
	var failure *api.APIError
	if !errors.As(err, &failure) || failure.Status != status {
		t.Fatalf("expected HTTP %d, got %v", status, err)
	}
}
