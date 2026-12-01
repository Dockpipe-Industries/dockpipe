package remotecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

func TestOIDCBrowserPromptUsesThePrivateGUIFrame(t *testing.T) {
	link, err := url.Parse("https://identity.example.invalid/authorize?state=test")
	if err != nil {
		t.Fatal(err)
	}

	var output, instructions bytes.Buffer
	ctx := context.WithValue(context.Background(), hardwareInteractionModeKey{}, "gui")
	if err := writeOIDCBrowserPrompt(ctx, link, &output, &instructions); err != nil {
		t.Fatal(err)
	}

	var event map[string]string
	if err := json.Unmarshal(output.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	if len(event) != 2 || event["event"] != "oidc-browser-sign-in" ||
		event["url"] != link.String() || instructions.Len() != 0 {
		t.Fatalf("incorrect GUI sign-in output: %v, %q", event, instructions.String())
	}
}

func TestBrokerOIDCSettingsAreOptionalAndFailClosed(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "remote")
	if err := remoteio.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	if err := configureBrokerOIDC(ctx, root, nil); err != nil {
		t.Fatalf("broker without an OIDC configuration: %v", err)
	}

	path := filepath.Join(root, "oidc.json")
	config := brokerOIDCSettings{
		Issuer:      "https://identity.example.invalid",
		ClientID:    "dockpipe-test",
		RedirectURI: "https://broker.example.invalid/other-callback",
	}
	if err := remoteio.WritePrivate(path, config); err != nil {
		t.Fatal(err)
	}
	if err := configureBrokerOIDC(ctx, root, nil); err == nil || !strings.Contains(err.Error(), "callback path") {
		t.Fatalf("incorrect callback path did not fail configuration: %v", err)
	}

	config.RedirectURI = "https://broker.example.invalid" + remoteio.ScopedOIDCCallbackPath
	config.ClientSecretEnv = "DOCKPIPE_TEST_MISSING_OIDC_SECRET"
	t.Setenv(config.ClientSecretEnv, "")
	if err := remoteio.WritePrivate(path, config); err != nil {
		t.Fatal(err)
	}
	if err := configureBrokerOIDC(ctx, root, nil); err == nil || !strings.Contains(err.Error(), "client secret is unavailable") {
		t.Fatalf("missing secret reference did not fail configuration: %v", err)
	}
}

func TestBuiltinOIDCSettingsLoadBeforeThePublicEdgeStarts(t *testing.T) {
	root := filepath.Join(t.TempDir(), "remote")
	if err := remoteio.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}

	state := remoteio.BrokerState{
		Schema: contract.Version, AdminHash: remoteio.Hash("fixture"),
		Nodes: map[string]remoteio.Enrollment{}, Jobs: map[string]contract.Job{},
	}
	if err := remoteio.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	config := builtinOIDCSettings{Issuer: "https://issuer.example.invalid/oidc", ClientID: "dockpipe-test"}
	if err := remoteio.WritePrivate(filepath.Join(root, "oidc-issuer.json"), config); err != nil {
		t.Fatal(err)
	}

	broker, err := remoteio.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := configureBrokerOIDC(context.Background(), root, broker); err != nil {
		t.Fatal(err)
	}

	result := httptest.NewRecorder()
	broker.ServeHTTP(result, httptest.NewRequest(http.MethodGet, config.Issuer+"/.well-known/openid-configuration", nil))
	var discovery struct {
		Issuer string `json:"issuer"`
	}
	if result.Code != http.StatusOK || json.Unmarshal(result.Body.Bytes(), &discovery) != nil ||
		discovery.Issuer != config.Issuer {
		t.Fatalf("configured issuer was not discoverable: HTTP %d", result.Code)
	}
}

func TestBrokerOIDCRecoversProviderWithoutBlockingOtherRequests(t *testing.T) {
	var attempts atomic.Int32
	retry := make(chan struct{})
	offline := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch attempts.Add(1) {
		case 1:
			http.NotFound(w, r)
			return
		case 2:
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		case 3:
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("{"))
			return
		case 4:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issuer":"https://invalid.example"}`))
			close(offline)
			return
		}
		select {
		case <-retry:
		case <-r.Context().Done():
			return
		}
		issuer := "https://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/authorize",
			"token_endpoint":                        issuer + "/token",
			"jwks_uri":                              issuer + "/keys",
			"token_endpoint_auth_methods_supported": []string{"none"},
		})
	}))
	defer provider.Close()
	root := filepath.Join(t.TempDir(), "broker")
	workerToken := strings.Repeat("b", 64)
	state := remoteio.BrokerState{
		Schema: contract.Version, AdminHash: remoteio.Hash("operator"), Jobs: map[string]contract.Job{},
		Nodes: map[string]remoteio.Enrollment{"enrolled": {TokenHash: remoteio.Hash(workerToken)}},
	}
	if err := remoteio.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	broker, err := remoteio.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	config := remoteio.NetworkOIDCConfig{Issuer: provider.URL, ClientID: "client", RedirectURI: "https://broker.example.invalid" + remoteio.ScopedOIDCCallbackPath}
	done := make(chan error, 1)
	go func() { done <- connectBrokerOIDC(ctx, broker, config, provider.Client().Transport, time.Millisecond) }()
	select {
	case <-offline:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	result := httptest.NewRecorder()
	poll := httptest.NewRequest(http.MethodPost, "/v1/next", strings.NewReader(`{"session":"`+strings.Repeat("c", 64)+`"}`))
	poll.Header.Set("Authorization", "Bearer "+workerToken)
	broker.ServeHTTP(result, poll)
	if result.Code != http.StatusOK || strings.TrimSpace(result.Body.String()) != "null" {
		t.Fatalf("enrolled worker could not poll while discovery was unavailable: %d %s", result.Code, result.Body)
	}
	close(retry)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
