package remote

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrokerAddressRejectsOccupantExceptVerifiedRestart(t *testing.T) {
	root, _, _, server := testBroker(t)
	other, _, _, _ := testBroker(t)
	ctx := context.Background()
	for _, state := range []string{"", t.TempDir(), other} {
		err := CheckBrokerAddress(ctx, server.URL, state)
		if err == nil || !strings.Contains(err.Error(), "already running") {
			t.Fatalf("failed to block conflicting broker: %v", err)
		}
	}
	if err := CheckBrokerAddress(ctx, server.URL, root); err != nil {
		t.Fatalf("blocked signed restart: %v", err)
	}
}

func TestBrokerAddressProbe(t *testing.T) {
	for _, status := range []int{200, 302, 403, 404, 502, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/health" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected broker preflight request")
				}
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(status)
			}))
			defer server.Close()

			err := CheckBrokerAddress(context.Background(), server.URL, "")
			if (err == nil) != (status == 404 || status == 502) {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := CheckBrokerAddress(ctx, "https://example.invalid", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
}
