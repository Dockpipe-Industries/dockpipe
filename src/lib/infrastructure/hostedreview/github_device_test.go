package hostedreview

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestGitHubDeviceSignInExposesOnlyUserCodeAndWaitsForAuthorization(t *testing.T) {
	const clientID = "Iv1.fixture001"
	const userCode = "ABCD-1234"
	deviceCode := strings.Repeat("a", 40)
	token := "ghu_" + strings.Repeat("b", 36)
	polls := 0

	transport := reviewTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "github.com" || request.Method != http.MethodPost {
			t.Fatal("unexpected GitHub sign-in destination")
		}
		if err := request.ParseForm(); err != nil || request.Form.Get("client_id") != clientID {
			t.Fatal("GitHub App client ID was not submitted correctly")
		}

		var body string
		switch request.URL.Path {
		case "/login/device/code":
			body = fmt.Sprintf(`{"device_code":%q,"user_code":%q,"verification_uri":%q,"expires_in":900,"interval":5}`, deviceCode, userCode, gitHubVerificationURL)
		case "/login/oauth/access_token":
			if request.Form.Get("device_code") != deviceCode || request.Form.Get("grant_type") != gitHubDeviceGrant {
				t.Fatal("invalid device authorization grant")
			}
			polls++
			if polls == 1 {
				body = `{"error":"authorization_pending"}`
			} else {
				body = fmt.Sprintf(`{"access_token":%q,"token_type":"bearer"}`, token)
			}
		default:
			t.Fatal("unexpected GitHub sign-in endpoint")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	challenge, err := startGitHubDeviceSignIn(context.Background(), &http.Client{Transport: transport}, clientID)
	if err != nil {
		t.Fatal(err)
	}
	if challenge.UserCode() != userCode || challenge.VerificationURL() != gitHubVerificationURL || challenge.interval != 5*time.Second {
		t.Fatal("the device flow discarded its verification URI, display code, or polling interval")
	}
	challenge.interval = time.Millisecond
	got, err := challenge.Wait(context.Background())
	if err != nil || got != token || polls != 2 {
		t.Fatal("the device flow did not wait for GitHub authorization and return the app user token")
	}
}

func TestGitHubDeviceSignInRejectsUnexpectedVerificationURL(t *testing.T) {
	transport := reviewTransport(func(request *http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"device_code":%q,"user_code":"ABCD-1234","verification_uri":"https://example.invalid/login/device","expires_in":900,"interval":5}`, strings.Repeat("a", 40))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	challenge, err := startGitHubDeviceSignIn(context.Background(), &http.Client{Transport: transport}, "Iv1.fixture001")
	if err == nil || challenge != nil {
		t.Fatal("the device flow accepted an unexpected verification URL")
	}
}
