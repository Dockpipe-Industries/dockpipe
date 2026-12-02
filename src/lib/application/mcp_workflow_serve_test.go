//go:build linux

package application

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const workflowMCPFixture = `name: mcp-fixture
steps:
  - kind: host
    cmd: |
      while [ ! -f release ]; do sleep 0.05; done
      test -z "$DOCKPIPE_MCP_TOKEN$DOCKPIPE_MCP_OPERATOR_TOKEN" || exit 9
      printf 'dockpipe-mcp-marker\n'
`

func TestWorkflowMCPSecondClientRetrievesResult(t *testing.T) {
	const callerToken = "fixture-caller-token-000000000000000"
	const operatorToken = "fixture-operator-token-000000000000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", operatorToken)

	workspace := t.TempDir()
	fixture := filepath.Join(workspace, "config.yml")
	if err := os.WriteFile(fixture, []byte(workflowMCPFixture), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := serveWorkflowMCP(ctx, []string{"--workdir", workspace, "--workflow-file", fixture}, writer)
		_ = writer.CloseWithError(err)
		done <- err
	}()
	t.Cleanup(func() {
		stop()
		_ = reader.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	address, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatalf("read server address: %v", err)
	}
	baseURL := strings.TrimSpace(address)

	requestWithOrigin, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/runs/unknown", nil)
	if err != nil {
		t.Fatal(err)
	}
	requestWithOrigin.Header.Set("Origin", "https://untrusted.invalid")
	requestWithOrigin.Header.Set("Authorization", "Bearer "+callerToken)
	response, err := http.DefaultClient.Do(requestWithOrigin)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("expected cross-origin denial, got HTTP %d", response.StatusCode)
	}

	clientA := connectWorkflowMCP(t, ctx, baseURL, callerToken)
	defer clientA.Close()
	tools, err := clientA.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 3 {
		t.Fatalf("discover tools: %+v, %v", tools, err)
	}
	invalid := callWorkflowMCP[api.Validation](t, ctx, clientA, "dockpipe.workflow.validate", api.ValidateRequest{YAML: "steps: ["})
	if invalid.RevisionID != "" || len(invalid.Diagnostics) == 0 {
		t.Fatalf("invalid workflow accepted: %+v", invalid)
	}
	valid := callWorkflowMCP[api.Validation](t, ctx, clientA, "dockpipe.workflow.validate", api.ValidateRequest{YAML: workflowMCPFixture})
	if valid.RevisionID == "" || valid.RevisionID != valid.Digest {
		t.Fatalf("missing revision: %+v", valid)
	}

	caller := api.NewClient(baseURL, callerToken, http.DefaultClient)
	operator := api.NewClient(baseURL, operatorToken, http.DefaultClient)
	request := api.StartRequest{RevisionID: valid.RevisionID, Target: "local", IdempotencyKey: "workflow-run"}
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	_, err = caller.Approve(ctx, api.ApprovalRequest{RevisionID: valid.RevisionID})
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: valid.RevisionID})
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = approval.ID
	mismatched := request
	mismatched.RevisionID = "different-revision"
	_, err = caller.Start(ctx, mismatched)
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)

	if err := os.WriteFile(fixture, []byte("name: changed after approval\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	run := callWorkflowMCP[api.Run](t, ctx, clientA, "dockpipe.workflow.run", request)
	if run.ID == "" || run.Status != "running" {
		t.Fatalf("run did not start: %+v", run)
	}
	if err := clientA.Close(); err != nil {
		t.Fatal(err)
	}

	clientB := connectWorkflowMCP(t, ctx, baseURL, callerToken)
	defer clientB.Close()
	active := callWorkflowMCP[api.Run](t, ctx, clientB, "dockpipe.run.get", api.RunRequest{RunID: run.ID})
	if active.Status != "running" {
		t.Fatalf("second client could not see active run: %+v", active)
	}
	retry, err := caller.Start(ctx, request)
	if err != nil || retry.ID != run.ID {
		t.Fatalf("retry created a different run: %+v, %v", retry, err)
	}
	request.IdempotencyKey = "another-run"
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	unauthorized := api.NewClient(baseURL, "invalid-caller-token", http.DefaultClient)
	_, err = unauthorized.Get(ctx, run.ID)
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)

	if err := os.WriteFile(filepath.Join(workspace, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
		result := callWorkflowMCP[api.Run](t, ctx, clientB, "dockpipe.run.get", api.RunRequest{RunID: run.ID})
		if result.Status == "running" {
			continue
		}
		if result.Status != "succeeded" || result.ExitCode == nil || *result.ExitCode != 0 || result.Output != "dockpipe-mcp-marker\n" {
			t.Fatalf("unexpected terminal result: %+v", result)
		}
		break
	}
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
