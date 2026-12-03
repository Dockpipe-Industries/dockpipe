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
	"sync"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const workflowMCPFixture = `name: mcp-fixture
steps:
  - kind: host
    cmd: |
      while [ ! -f release ]; do sleep 0.05; done
      test -z "$DOCKPIPE_MCP_TOKEN$DOCKPIPE_MCP_OPERATOR_TOKEN" || exit 9
      test -n "$DOCKPIPE_RUN_ID" && test -f "$DOCKPIPE_RUN_FILE" || exit 10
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

	ctx, stop := context.WithTimeout(context.Background(), 16*time.Second)
	defer stop()
	capabilities := filepath.Join(workspace, "capabilities.json")
	config := `{"enable":["files.read","files.write","git.read","catalog","environments","system","containers.read","containers.control","remote","desktop","terminal","browser","commands"],"scoped_remote_state":"` + t.TempDir() + `","command_profiles":{"probe":{"executable":"/bin/echo","arguments":["profile-marker"]},"hold":{"executable":"/bin/sh","arguments":["-c","printf 'ready\\n'; sleep 20"]}}}`
	if err := os.WriteFile(capabilities, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	baseURL, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--workflow-file", fixture, "--capabilities-file", capabilities)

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
	discovered := 0
	for _, err := range clientA.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		discovered++
	}
	if discovered < 25 {
		t.Fatalf("discover tools: found %d", discovered)
	}
	type fileResult struct {
		Result struct {
			Content []byte `json:"content"`
		} `json:"result"`
	}
	file := callWorkflowMCP[fileResult](t, ctx, clientA, "dockpipe.files.read", map[string]any{
		"action": "read", "path": "config.yml",
	})
	if string(file.Result.Content) != workflowMCPFixture {
		t.Fatalf("file tool returned the wrong bytes")
	}
	probe := callWorkflowMCP[struct {
		Result mcpCommandResult `json:"result"`
	}](t, ctx, clientA, "dockpipe.cli.invoke", map[string]string{"profile": "probe"})
	if probe.Result.Output != "profile-marker\n" || probe.Result.ExitCode != 0 || probe.Result.RunID == "" {
		t.Fatalf("unexpected command profile result: %+v", probe)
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
	profileRun, err := caller.InvokeCommandProfile(ctx, api.CommandProfileRequest{Profile: "probe"})
	if err != nil || profileRun.Output != probe.Result.Output || profileRun.ExitCode != probe.Result.ExitCode {
		t.Fatalf("REST SDK command profile result differed from MCP: %+v, %v", profileRun, err)
	}
	descriptors, err := caller.Capabilities(ctx)
	if err != nil || len(descriptors) != discovered-10 {
		t.Fatalf("MCP and REST capability catalogs disagree: %d, %v", len(descriptors), err)
	}
	_, err = caller.BrowserCatalog(ctx)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	_, err = caller.BrowserAction(ctx, api.BrowserRequest{ID: "missing-session"})
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	foundFileWrite := false
	for _, descriptor := range descriptors {
		if descriptor.Name == "dockpipe.files.write" {
			foundFileWrite = true
			var schema struct {
				Properties map[string]struct {
					ContentEncoding string `json:"contentEncoding"`
				} `json:"properties"`
			}
			if err := json.Unmarshal(descriptor.InputSchema, &schema); err != nil ||
				schema.Properties["content"].ContentEncoding != "base64" {
				t.Fatalf("file content schema does not describe base64: %s", descriptor.InputSchema)
			}
		}
	}
	if !foundFileWrite {
		t.Fatal("both discovery surfaces must include the enabled file-write capability")
	}
	_, err = caller.Invoke(ctx, "dockpipe.files.read", json.RawMessage(`{"action":"delete","path":"config.yml"}`))
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	_, err = caller.Invoke(ctx, "dockpipe.cli.invoke", json.RawMessage(`{"profile":"probe","arguments":["unexpected"]}`))
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)

	_, err = caller.Invoke(ctx, "dockpipe.remote.catalog", json.RawMessage(`{}`))
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	operator := api.NewClient(baseURL, operatorToken, http.DefaultClient)
	request := api.StartRequest{RevisionID: valid.RevisionID, Target: "local", IdempotencyKey: "workflow-run"}
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	_, err = caller.Approve(ctx, api.ApprovalRequest{RevisionID: valid.RevisionID})
	requireWorkflowHTTPStatus(t, err, http.StatusUnauthorized)
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: valid.RevisionID, Digest: valid.Digest})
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
	var monitored contract.Job
	ref, err := json.Marshal(api.RunRequest{RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		result, err := caller.Invoke(ctx, "dockpipe.run.monitor", ref)
		if err == nil {
			if err := json.Unmarshal(result, &monitored); err != nil {
				t.Fatal(err)
			}
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(25 * time.Millisecond):
		}
	}
	if monitored.ID != run.ID || monitored.RequestedBy == "" || monitored.Target.Fingerprint == "" || monitored.BundleHash == "" ||
		(monitored.Status != "queued" && monitored.Status != "running") {
		t.Fatalf("active run did not enter the Dockpipe job monitor: %+v", monitored)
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
	observed, err := caller.Invoke(ctx, "dockpipe.run.monitor", ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(observed, &monitored); err != nil || monitored.ID != run.ID || monitored.Status != "success" ||
		monitored.Result == nil || monitored.Result.Log != "dockpipe-mcp-marker\n" {
		t.Fatalf("Dockpipe job monitor lost the final run: %+v, %v", monitored, err)
	}

	profileInput := map[string]string{"profile": "hold", "idempotency_key": "detached-profile-test"}
	profile := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, clientB, "dockpipe.cli.profile.start", profileInput).Result
	if profile.ID == "" || profile.Status != "queued" || profile.RequestedBy == "" || profile.BundleHash == "" {
		t.Fatalf("command profile did not enter the broker queue: %+v", profile)
	}
	if err := clientB.Close(); err != nil {
		t.Fatal(err)
	}
	clientC := connectWorkflowMCP(t, ctx, baseURL, callerToken)
	defer clientC.Close()
	retryProfile := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, clientC, "dockpipe.cli.profile.start", profileInput).Result
	if retryProfile.Submission != profile.Submission {
		t.Fatalf("profile retry queued different work: %+v", retryProfile)
	}
	_, err = caller.Invoke(ctx, "dockpipe.cli.profile.start", json.RawMessage(`{"profile":"probe","idempotency_key":"detached-profile-test"}`))
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	var live contract.LiveLogView
	for ctx.Err() == nil {
		live = callWorkflowMCP[struct{ Result contract.LiveLogView }](t, ctx, clientC, "dockpipe.run.monitor.log", api.RunRequest{RunID: profile.ID}).Result
		if len(live.Log.Data) != 0 {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
	if live.ID != profile.ID || live.Status != "running" || string(live.Log.Data) != "ready\n" {
		t.Fatalf("the broker did not capture live profile output: %+v", live)
	}
	cancelled := callWorkflowMCP[struct{ Result contract.Job }](t, ctx, clientC, "dockpipe.run.monitor.cancel", api.RunRequest{RunID: profile.ID}).Result
	if cancelled.ID != profile.ID || !cancelled.CancelRequested {
		t.Fatalf("the second client did not cancel the monitored profile: %+v", cancelled)
	}
	for cancelled.Status != "cancelled" && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
			cancelled = callWorkflowMCP[struct{ Result contract.Job }](t, ctx, clientC, "dockpipe.run.monitor", api.RunRequest{RunID: profile.ID}).Result
		}
	}
	if cancelled.Status != "cancelled" {
		t.Fatalf("the broker did not confirm profile cancellation: %+v", cancelled)
	}
}

func TestMCPCapabilitiesRejectScopedStateInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "capabilities.json")
	config, err := json.Marshal(mcpCapabilityConfig{Enable: []string{"files.read", "remote"}, ScopedState: root})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = loadMCPCapabilities(root, path)
	if err == nil || !strings.Contains(err.Error(), "outside the served workspace") {
		t.Fatalf("expected a credentials scope failure, got %v", err)
	}
}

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
