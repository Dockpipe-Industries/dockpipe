package remote

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMachineChallengeFailureBeforeDispatch(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		retry  bool
	}{
		{"admission", http.StatusUnauthorized, false},
		{"forbidden", http.StatusForbidden, false},
		{"timeout", http.StatusRequestTimeout, true},
		{"capacity", http.StatusTooManyRequests, true},
		{"unavailable", http.StatusServiceUnavailable, true},
		{"malformed", http.StatusOK, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, worker, _, _, _, _ := featureFixture(t)
			const privateText = "private upstream message"
			calls := 0
			worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.Path != "/v1/machine-challenge" {
					t.Fatalf("dispatched %s after failed challenge", request.URL.Path)
				}

				calls++
				return &http.Response{
					StatusCode: test.status,
					Body:       io.NopCloser(strings.NewReader(privateText)),
				}, nil
			})

			waits := 0
			err := retryCall(t.Context(), func() error {
				return worker.Call(t.Context(), "/v1/next", nil, nil)
			}, func(context.Context, time.Duration) bool {
				waits++
				return true
			})

			if err == nil || strings.Contains(err.Error(), privateText) || IsAuthenticatedRejection(err) {
				t.Fatalf("unexpected preflight result: %v", err)
			}

			if (waits > 0) != test.retry || calls != waits+1 {
				t.Fatalf("got %d calls and %d waits for %v", calls, waits, err)
			}

			switch test.status {
			case http.StatusUnauthorized:
				if !errors.Is(err, ErrMachineAdmissionRejected) {
					t.Fatalf("lost admission error: %v", err)
				}
			case http.StatusOK:
				if !strings.Contains(err.Error(), "invalid broker challenge response") {
					t.Fatalf("lost malformed response diagnostic: %v", err)
				}
			default:
				var status *HTTPError
				if !errors.As(err, &status) || status.StatusCode != test.status || status.authenticated {
					t.Fatalf("lost unverified challenge status: %v", err)
				}
			}
		})
	}
}
