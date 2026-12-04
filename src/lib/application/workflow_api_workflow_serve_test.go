//go:build linux

package application

import (
	"context"
	"dockpipe/src/lib/application/internal/workflowapi"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	contract "dockpipe/src/lib/domain/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const workflowAPIFixture = `name: api-fixture
steps:
  - kind: host
    cmd: |
      test -n "$DOCKPIPE_RUN_ID" && test -n "$DOCKPIPE_RUN_FILE" || exit 10
      while [ ! -f release ] || [ ! -f "$DOCKPIPE_RUN_FILE" ]; do sleep 0.05; done
      test -z "$DOCKPIPE_API_TOKEN$DOCKPIPE_API_OPERATOR_TOKEN" || exit 9
      printf 'dockpipe-api-marker\n'
`

func TestWorkflowOutputRemainsBoundedAfterJSONRoundTrip(t *testing.T) {
	const limit = workflowapi.MaxOutputBytes
	for _, test := range []struct {
		name      string
		writes    []string
		want      string
		truncated bool
	}{
		{"incomplete final rune", []string{strings.Repeat("a", limit-1), "€"}, strings.Repeat("a", limit-1), true},
		{"rune split across writes", []string{"\xe2", "\x82\xac"}, "€", false},
		{"binary output expands", []string{strings.Repeat("a", limit-1), "\xff"}, strings.Repeat("a", limit-1), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output workflowOutput
			for _, data := range test.writes {
				if _, err := output.Write([]byte(data)); err != nil {
					t.Fatal(err)
				}
			}

			result, truncated := output.text()
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var restored string
			if err := json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if restored != test.want || !utf8.ValidString(result) || len(restored) > limit || truncated != test.truncated {
				t.Fatalf("unexpected output after JSON round-trip: length %d, truncated %v", len(restored), truncated)
			}
		})
	}
}

func TestWorkflowRESTSecondClientRetrievesResult(t *testing.T) {
	const callerToken = "fixture-caller-token-000000000000000"
	const operatorToken = "fixture-operator-token-000000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)

	workspace := t.TempDir()
	fixture := filepath.Join(workspace, "config.yml")
	if err := os.WriteFile(fixture, []byte(workflowAPIFixture), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithTimeout(context.Background(), 16*time.Second)
	defer stop()
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	scopedStateJSON, err := json.Marshal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := `{"enable":["files.read","files.write","git.read","catalog","environments","system","containers.read","containers.control","remote","desktop","terminal","browser","commands"],"scoped_remote_state":` + string(scopedStateJSON) + `,"command_profiles":{"probe":{"executable":"/bin/echo","arguments":["profile-marker"]},"hold":{"executable":"/bin/sh","arguments":["-c","printf 'ready\\n'; sleep 20"]}}}`
	if err := os.WriteFile(capabilities, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	baseURL, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--workflow-file", fixture, "--capabilities-file", capabilities)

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

	clientA := api.NewClient(baseURL, callerToken, nil)
	file := callWorkflowCapability[api.FileResult](t, ctx, clientA, "dockpipe.files.read", api.FileRequest{
		Action: "read", Path: "config.yml",
	})
	if string(file.Content) != workflowAPIFixture {
		t.Fatal("file capability returned the wrong bytes")
	}

	probe := callWorkflowCapability[api.CommandProfileResult](t, ctx, clientA, "dockpipe.cli.invoke", api.CommandProfileRequest{Profile: "probe"})
	if probe.Output != "profile-marker\n" || probe.ExitCode != 0 || probe.RunID == "" {
		t.Fatalf("unexpected command profile result: %+v", probe)
	}

	invalid, invalidErr := clientA.Validate(ctx, api.ValidateRequest{YAML: "steps: ["})
	if invalidErr != nil {
		t.Fatal(invalidErr)
	}
	if invalid.RevisionID != "" || len(invalid.Diagnostics) == 0 {
		t.Fatalf("invalid workflow accepted: %+v", invalid)
	}
	valid, validErr := clientA.Validate(ctx, api.ValidateRequest{YAML: workflowAPIFixture})
	if validErr != nil {
		t.Fatal(validErr)
	}
	if valid.RevisionID == "" || valid.RevisionID != valid.Digest {
		t.Fatalf("missing revision: %+v", valid)
	}

	caller := api.NewClient(baseURL, callerToken, http.DefaultClient)
	profileRun, err := caller.InvokeCommandProfile(ctx, api.CommandProfileRequest{Profile: "probe"})
	if err != nil || profileRun.Output != probe.Output || profileRun.ExitCode != probe.ExitCode {
		t.Fatalf("typed and raw REST command profile results differed: %+v, %v", profileRun, err)
	}
	descriptors, err := caller.Capabilities(ctx)
	if err != nil || len(descriptors) < 15 {
		t.Fatalf("REST capability catalog was incomplete: %d, %v", len(descriptors), err)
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
		t.Fatal("discovery must include the enabled file-write capability")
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

	run, runErr := clientA.Start(ctx, request)
	if runErr != nil {
		t.Fatal(runErr)
	}
	if run.ID == "" || run.Status != "running" {
		t.Fatalf("run did not start: %+v", run)
	}

	clientB := api.NewClient(baseURL, callerToken, nil)
	active, activeErr := clientB.Get(ctx, run.ID)
	if activeErr != nil {
		t.Fatal(activeErr)
	}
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
		result, resultErr := clientB.Get(ctx, run.ID)
		if resultErr != nil {
			t.Fatal(resultErr)
		}
		if result.Status == "running" {
			continue
		}
		if result.Status != "succeeded" || result.ExitCode == nil || *result.ExitCode != 0 || result.Output != "dockpipe-api-marker\n" {
			t.Fatalf("unexpected terminal result: %+v", result)
		}
		break
	}
	observed, err := caller.Invoke(ctx, "dockpipe.run.monitor", ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(observed, &monitored); err != nil || monitored.ID != run.ID || monitored.Status != "success" ||
		monitored.Result == nil || monitored.Result.Log != "dockpipe-api-marker\n" {
		t.Fatalf("Dockpipe job monitor lost the final run: %+v, %v", monitored, err)
	}

	profileInput := map[string]string{"profile": "hold", "idempotency_key": "detached-profile-test"}
	profile := callWorkflowCapability[contract.Job](t, ctx, clientB, "dockpipe.cli.profile.start", profileInput)
	if profile.ID == "" || profile.Status != "queued" || profile.RequestedBy == "" || profile.BundleHash == "" {
		t.Fatalf("command profile did not enter the broker queue: %+v", profile)
	}
	clientC := api.NewClient(baseURL, callerToken, nil)
	retryProfile := callWorkflowCapability[contract.Job](t, ctx, clientC, "dockpipe.cli.profile.start", profileInput)
	if retryProfile.Submission != profile.Submission {
		t.Fatalf("profile retry queued different work: %+v", retryProfile)
	}
	_, err = caller.Invoke(ctx, "dockpipe.cli.profile.start", json.RawMessage(`{"profile":"probe","idempotency_key":"detached-profile-test"}`))
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)
	var live contract.LiveLogView
	for ctx.Err() == nil {
		live = callWorkflowCapability[contract.LiveLogView](t, ctx, clientC, "dockpipe.run.monitor.log", api.RunRequest{RunID: profile.ID})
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
	cancelled := callWorkflowCapability[contract.Job](t, ctx, clientC, "dockpipe.run.monitor.cancel", api.RunRequest{RunID: profile.ID})
	if cancelled.ID != profile.ID || !cancelled.CancelRequested {
		t.Fatalf("the second client did not cancel the monitored profile: %+v", cancelled)
	}
	for cancelled.Status != "cancelled" && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
			cancelled = callWorkflowCapability[contract.Job](t, ctx, clientC, "dockpipe.run.monitor", api.RunRequest{RunID: profile.ID})
		}
	}
	if cancelled.Status != "cancelled" {
		t.Fatalf("the broker did not confirm profile cancellation: %+v", cancelled)
	}
}

func TestRESTCapabilitiesRejectScopedStateInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "capabilities.json")
	config, err := json.Marshal(workflowCapabilityConfig{Enable: []string{"files.read", "remote"}, ScopedState: root})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = loadWorkflowCapabilities(root, path)
	if err == nil || !strings.Contains(err.Error(), "outside the served workspace") {
		t.Fatalf("expected a credentials scope failure, got %v", err)
	}
}

func TestWorkflowRESTListenerOmitsMCP(t *testing.T) {
	const caller = "fixture-caller-token-000000000000000"
	const operator = "fixture-operator-token-000000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", caller)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operator)
	workspace := t.TempDir()
	baseURL, _ := startWorkflowAPITestServer(t, t.Context(), "--workdir", workspace,
		"--allow-submitted-workflows")
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+caller)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("workflow listener registered MCP: HTTP %d", response.StatusCode)
	}

	client := api.NewClient(baseURL, caller, nil)
	validation, err := client.Validate(t.Context(), api.ValidateRequest{YAML: "name: rest-only\nsteps:\n  - kind: host\n    cmd: 'printf rest-only'\n"})
	if err != nil || validation.RevisionID == "" {
		t.Fatalf("REST validation failed: %+v, %v", validation, err)
	}
	start := api.StartRequest{RevisionID: validation.RevisionID, Target: "local", IdempotencyKey: "rest-only"}
	_, err = client.Start(t.Context(), start)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	reviewer := api.NewClient(baseURL, operator, nil)
	approval, err := reviewer.Approve(t.Context(), api.ApprovalRequest{RevisionID: validation.RevisionID, Digest: validation.Digest})
	if err != nil {
		t.Fatal(err)
	}
	start.ApprovalID = approval.ID
	run, err := client.Start(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	second := api.NewClient(baseURL, caller, nil)
	completed := waitRESTRun(t, t.Context(), second, run.ID)
	if completed.Status != "succeeded" || !strings.Contains(completed.Output, "rest-only") {
		t.Fatalf("fresh REST client could not retrieve the result: %+v", completed)
	}
	job, err := second.MonitorRunSummary(t.Context(), run.ID)
	if err != nil || job.ID != run.ID {
		t.Fatalf("REST-only run did not use the embedded monitor: %+v, %v", job, err)
	}
}
