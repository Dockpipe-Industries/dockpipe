package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func testBroker(t *testing.T) (string, *Broker, *Client, *httptest.Server) {
	t.Helper()
	root := privateTestDirectory(t)
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	admin, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	state := BrokerState{Schema: contract.Version, AdminHash: Hash(admin), Nodes: map[string]Enrollment{}, Jobs: map[string]contract.Job{}}
	if err := WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	broker, err := NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	authority, _ := testSecurityAuthority(t, broker)
	server := httptest.NewServer(broker)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, admin)
	if err != nil {
		t.Fatal(err)
	}
	client.HTTP.Transport = brokerFixtureTransport{RoundTripper: client.HTTP.Transport, broker: broker}
	client.OperatorProof = func(ctx context.Context, path string, body []byte) (SecurityProof, error) {
		return authority.Sign(ctx, broker.state.Identity.PublicKey, path, bodyDigest(body))
	}
	t.Cleanup(client.HTTP.CloseIdleConnections)
	return root, broker, client, server
}

// brokerFixtureTransport lets execution tests load pre-existing legacy enrollment
// without exposing a production enrollment bypass. Hardware pairing has its own
// cryptographic integration tests.
type brokerFixtureTransport struct {
	http.RoundTripper
	broker *Broker
}

func enroll(t *testing.T, admin *Client, node string) (string, contract.Invitation) {
	t.Helper()
	broker := admin.HTTP.Transport.(brokerFixtureTransport).broker
	token, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	invitation := contract.Invitation{Schema: contract.Version, Node: node, Secret: secret, ExpiresAt: time.Now().Add(time.Minute)}
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	broker.state.Nodes[node] = Enrollment{SecretHash: Hash(secret), ExpiresAt: invitation.ExpiresAt, TokenHash: Hash(token)}
	if err := broker.save(); err != nil {
		t.Fatal(err)
	}
	return token, invitation
}

func TestBrokerIdentityIdempotenceAndRecovery(t *testing.T) {
	root, broker, admin, server := testBroker(t)
	token, invitation := enroll(t, admin, "mac")
	worker, _ := NewClient(server.URL, token)
	defer worker.HTTP.CloseIdleConnections()
	ctx := context.Background()
	otherToken, _ := Secret()
	if err := admin.Call(ctx, "/v1/pair", map[string]string{"node": "mac", "secret": invitation.Secret, "token": otherToken}, nil); err == nil {
		t.Fatal("consumed invitation minted a new token")
	}
	if err := worker.Call(ctx, "/v1/submit", contract.Submission{ID: "unauthorized", Node: "mac", Profile: "bench"}, nil); err == nil {
		t.Fatal("worker submitted work")
	}
	request := contract.Submission{ID: "benchmark-1", Node: "mac", Profile: "bench"}
	for range 2 {
		if err := admin.Call(ctx, "/v1/submit", request, nil); err != nil {
			t.Fatal(err)
		}
	}
	changed := request
	changed.Profile = "other"
	if err := admin.Call(ctx, "/v1/submit", changed, nil); err == nil {
		t.Fatal("accepted different work under same ID")
	}
	var job contract.Job
	session, _ := Secret()
	if err := worker.Call(ctx, "/v1/next", map[string]string{"session": session}, &job); err != nil || job.ID != request.ID {
		t.Fatalf("claim: %v %+v", err, job)
	}
	otherSession, _ := Secret()
	var concurrentClaim contract.Job
	if err := worker.Call(ctx, "/v1/next", map[string]string{"session": otherSession}, &concurrentClaim); err != nil || concurrentClaim.Session != session {
		t.Fatalf("second session took ownership: %v %+v", err, concurrentClaim)
	}
	server.Close()
	reopened, err := NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.state.Jobs[job.ID].Status != "unknown" {
		t.Fatal("restart requeued claimed work")
	}
	result := contract.Result{Status: "success", ExitCode: 0, Artifacts: map[string][]byte{"results/result.json": []byte(`{"ok":true}`)}}
	if _, err := reopened.worker("mac", "/v1/result", marshal(t, map[string]any{"id": job.ID, "session": session, "result": result})); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.worker("mac", "/v1/result", marshal(t, map[string]any{"id": job.ID, "session": session, "result": result})); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.worker("other", "/v1/result", marshal(t, map[string]any{"id": job.ID, "session": session, "result": result})); err == nil {
		t.Fatal("cross-node result accepted")
	}
	result.Log = "changed"
	if _, err := reopened.worker("mac", "/v1/result", marshal(t, map[string]any{"id": job.ID, "session": session, "result": result})); err == nil {
		t.Fatal("conflicting result accepted")
	}
	if len(broker.state.Jobs) != 1 {
		t.Fatal("duplicate job")
	}
}

func marshal(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestBrokerRejectsRevocationExpiredPairingAndUnsafeArtifacts(t *testing.T) {
	_, broker, admin, server := testBroker(t)
	token, _ := enroll(t, admin, "mac")
	worker, _ := NewClient(server.URL, token)
	defer worker.HTTP.CloseIdleConnections()
	if err := admin.Call(context.Background(), "/v1/revoke", map[string]string{"id": "mac"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := worker.Call(context.Background(), "/v1/next", struct{}{}, nil); err == nil {
		t.Fatal("revoked node could poll")
	}
	secret, _ := Secret()
	broker.state.Nodes["expired"] = Enrollment{SecretHash: Hash(secret), ExpiresAt: time.Now().Add(-time.Minute)}
	if _, err := broker.pair(marshal(t, map[string]string{"node": "expired", "secret": secret, "token": token})); err == nil {
		t.Fatal("expired invitation accepted")
	}
	for _, path := range []string{"../secret", "/etc/passwd", "a/../../secret", "a\\b", "a/../b"} {
		if err := (contract.Result{Status: "success", Artifacts: map[string][]byte{path: []byte("bad")}}).Validate(); err == nil {
			t.Fatalf("unsafe path %q", path)
		}
	}
}

func TestExecutorCancellationAndArtifactLinks(t *testing.T) {
	checkout := t.TempDir()
	executable := remoteTestExecutable(t, checkout, "sleep")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	result := Execute(ctx, executable, contract.Profile{Workdir: checkout, Workflow: "bench", TimeoutSeconds: 60})
	if result.Status != "failure" || !strings.Contains(result.Log, "deadline exceeded") || time.Since(started) > 3*time.Second {
		t.Fatalf("deadline failure not reported: %+v", result)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(checkout, "result")); err != nil {
		t.Fatal(err)
	}
	if _, err := collectArtifacts(contract.Profile{Workdir: checkout, Artifacts: []string{"result"}}); err == nil {
		t.Fatal("collected symlink")
	}
}

func TestClientRejectsUnsafeEndpointsAndBoundsLogs(t *testing.T) {
	for _, endpoint := range []string{"http://example.com", "http://localhost:80", "https://user:password@example.com", "https://example.com/path", "https://example.com?token=x"} {
		if _, err := NewClient(endpoint, "secret"); err == nil {
			t.Fatalf("accepted %s", endpoint)
		}
	}
	if err := Decode([]byte(`{} {}`), &struct{}{}); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	log := &boundedLog{}
	_, _ = log.Write([]byte(strings.Repeat("x", contract.MaxLog+10)))
	if len(log.data) != contract.MaxLog || !log.truncated {
		t.Fatal("log bounds failed")
	}
}

func TestHeartbeatFailureDiffersFromOperatorCancellation(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name     string
		rejected bool
	}{
		{name: "operator-cancelled"},
		{name: "heartbeat-rejected", rejected: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if scenario.rejected {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"cancel":true}`))
			}))
			t.Cleanup(server.Close)
			client, err := NewClient(server.URL, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.HTTP.CloseIdleConnections)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			checkout := t.TempDir()
			executable := remoteTestExecutable(t, checkout, "sleep")
			result := executeWithHeartbeat(ctx, client, executable,
				contract.Profile{Workdir: checkout, Workflow: "bench", TimeoutSeconds: 30}, "job", strings.Repeat("b", 64))

			expected := "cancelled"
			if scenario.rejected {
				expected = "failure"
			} else if ctx.Err() != nil {
				t.Fatalf("operator cancellation came from the fixture deadline: %v", ctx.Err())
			}
			if result.Status != expected {
				t.Fatalf("status=%s, want %s, log=%s", result.Status, expected, result.Log)
			}
			if scenario.rejected && !strings.Contains(result.Log, "broker heartbeat failed; execution stopped: HTTP 403") {
				t.Fatalf("heartbeat rejection cause absent: %s", result.Log)
			}
		})
	}
}

func privateTestDirectory(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "private")
	if err := PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	return root
}

func remoteTestExecutable(t *testing.T, checkout, mode string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(checkout, "helper-mode"), []byte(mode), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return executable
}

// Reuse the native test executable so process, argv, cancellation, and artifact
// assertions run on Windows as well as Unix without depending on a shell.
func TestMain(m *testing.M) {
	if os.Getenv("DOCKPIPE_REMOTE_TEST_CHILD") == "1" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	if os.Getenv("DOCKPIPE_REMOTE_WORKER") != "1" {
		os.Exit(m.Run())
	}
	if len(os.Args) != 5 || os.Args[1] != "--workdir" || os.Args[3] != "--workflow" || os.Args[4] != "bench" {
		os.Exit(20)
	}
	mode, err := os.ReadFile("helper-mode")
	if err != nil {
		os.Exit(21)
	}
	if string(mode) == "sleep" || string(mode) == "live-log" {
		if string(mode) == "live-log" {
			_, _ = os.Stdout.WriteString("workflow-running\n")
		}

		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "DOCKPIPE_REMOTE_TEST_CHILD=1")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(22)
		}
		_ = child.Wait()
		os.Exit(0)
	}
	count, err := os.OpenFile("count", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(23)
	}
	_, writeErr := count.WriteString("x")
	closeErr := count.Close()
	if writeErr != nil || closeErr != nil {
		os.Exit(24)
	}
	if err := os.MkdirAll("results", 0o700); err != nil {
		os.Exit(25)
	}
	if err := os.WriteFile(filepath.Join("results", "result.json"), []byte(`{"score":42}`), 0o600); err != nil {
		os.Exit(26)
	}
	_, _ = os.Stdout.WriteString("benchmark-complete")
	os.Exit(0)
}
