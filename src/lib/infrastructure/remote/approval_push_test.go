package remote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/infrastructure"
)

type approvalTransport func(*http.Request) (*http.Response, error)

func (send approvalTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return send(request)
}

func TestApprovalProviderRedaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "provider")
	if err := infrastructure.WritePrivateBytesExclusive(path, []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	config := approvalPushConfig{
		APNSTopic: "org.example.fixture", APNSBearerFile: path, APNSSandbox: true,
		FCMProject: "test-project", FCMBearerFile: path,
	}
	hint := ApprovalHint{Digest: Hash("opaque reference"), Expires: time.Now().Add(time.Minute)}
	for _, provider := range []string{"apns", "fcm"} {
		t.Run(provider, func(t *testing.T) {
			registration := PushRegistration{Provider: provider, Token: Hash("synthetic device")}
			calls := 0
			client := &http.Client{Transport: approvalTransport(func(request *http.Request) (*http.Response, error) {
				calls++
				if request.Method != "POST" || request.URL.Scheme != "https" || request.Header.Get("Authorization") != "Bearer fixture" {
					t.Fatal("incorrect provider request")
				}
				body, err := io.ReadAll(request.Body)
				var payload map[string]json.RawMessage
				if err != nil || json.Unmarshal(body, &payload) != nil || !strings.Contains(string(body), hint.Digest) {
					t.Fatal("invalid opaque notification")
				}
				if provider == "apns" {
					if request.URL.Host != "api.sandbox.push.apple.com" || len(payload) != 2 || payload["aps"] == nil || payload["approval"] == nil {
						t.Fatal("unexpected Apple fields")
					}
				} else {
					var message struct {
						Data         map[string]string
						Notification map[string]string
					}
					if request.URL.Host != "fcm.googleapis.com" || json.Unmarshal(payload["message"], &message) != nil ||
						len(message.Data) != 1 || message.Data["approval"] != hint.Digest || len(message.Notification) != 1 {
						t.Fatal("unexpected Firebase fields")
					}
				}
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
			})}
			if config.deliver(context.Background(), client, registration, hint) {
				t.Fatal("provider failure treated as success")
			}
			if calls != 1 {
				t.Fatalf("expected one request to the test provider, got %d", calls)
			}
			stale := hint
			stale.Expires = time.Now().Add(-time.Minute)
			config.deliver(t.Context(), client, registration, stale)
			registration.Token = "../other"
			config.deliver(t.Context(), client, registration, hint)
			if calls != 1 {
				t.Fatal("invalid route or expired hint dispatched")
			}
		})
	}
}
