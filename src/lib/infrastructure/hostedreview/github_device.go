package hostedreview

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var gitHubClientID = regexp.MustCompile(`^[A-Za-z0-9.]{8,80}$`)
var gitHubUserToken = regexp.MustCompile(`^ghu_[A-Za-z0-9_]{20,512}$`)
var gitHubUserCode = regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4}$`)
var gitHubDeviceCode = regexp.MustCompile(`^[a-zA-Z0-9]{40}$`)

const gitHubVerificationURL = "https://github.com/login/device"
const gitHubDeviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

// GitHubDeviceSignIn holds one pending provider challenge. Only UserCode and
// VerificationURL are exposed to the native view.
type GitHubDeviceSignIn struct {
	client     *http.Client
	clientID   string
	deviceCode string
	userCode   string
	expires    time.Time
	interval   time.Duration
}

func (signIn *GitHubDeviceSignIn) UserCode() string        { return signIn.userCode }
func (signIn *GitHubDeviceSignIn) VerificationURL() string { return gitHubVerificationURL }

type gitHubDeviceResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
	AccessToken     string `json:"access_token"`
	TokenType       string `json:"token_type"`
	Error           string `json:"error"`
}

func StartGitHubDeviceSignIn(ctx context.Context, clientID string) (*GitHubDeviceSignIn, error) {
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return startGitHubDeviceSignIn(ctx, client, clientID)
}

func startGitHubDeviceSignIn(ctx context.Context, client *http.Client, clientID string) (*GitHubDeviceSignIn, error) {
	if !gitHubClientID.MatchString(clientID) {
		return nil, errors.New("configure a GitHub App client ID to connect an account")
	}

	challenge, err := gitHubDevicePost(ctx, client, "/login/device/code", url.Values{"client_id": {clientID}})
	if err != nil {
		return nil, err
	}
	if challenge.Error == "device_flow_disabled" {
		return nil, errors.New("enable Device Flow in the settings for the configured GitHub App client ID")
	}
	if challenge.Error != "" || !gitHubDeviceCode.MatchString(challenge.DeviceCode) ||
		!gitHubUserCode.MatchString(challenge.UserCode) || challenge.VerificationURL != gitHubVerificationURL ||
		challenge.ExpiresIn < 1 || challenge.ExpiresIn > 900 || challenge.Interval < 1 || challenge.Interval > challenge.ExpiresIn {
		return nil, errors.New("GitHub returned an invalid device challenge")
	}

	return &GitHubDeviceSignIn{
		client: client, clientID: clientID, deviceCode: challenge.DeviceCode, userCode: challenge.UserCode,
		expires:  time.Now().Add(time.Duration(challenge.ExpiresIn) * time.Second),
		interval: time.Duration(challenge.Interval) * time.Second,
	}, nil
}

// Wait follows GitHub's advertised polling interval. Call it once for a
// challenge, with a context cancelled when the native sign-in view closes.
func (signIn *GitHubDeviceSignIn) Wait(ctx context.Context) (string, error) {
	ctx, cancel := context.WithDeadline(ctx, signIn.expires)
	defer cancel()
	interval := signIn.interval
	for {
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}

		response, err := gitHubDevicePost(ctx, signIn.client, "/login/oauth/access_token", url.Values{
			"client_id": {signIn.clientID}, "device_code": {signIn.deviceCode}, "grant_type": {gitHubDeviceGrant},
		})
		if err != nil {
			return "", err
		}
		switch response.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5 * time.Second
			if response.Interval > 0 && response.Interval <= 900 {
				interval = max(interval, time.Duration(response.Interval)*time.Second)
			}
		case "access_denied":
			return "", errors.New("GitHub sign-in was declined")
		case "expired_token", "token_expired":
			return "", errors.New("the GitHub sign-in code expired")
		case "":
			if response.TokenType != "bearer" || !gitHubUserToken.MatchString(response.AccessToken) {
				return "", errors.New("GitHub did not return an app user token")
			}
			return response.AccessToken, nil
		default:
			return "", errors.New("GitHub could not complete the device sign-in")
		}
	}
}

func gitHubDevicePost(ctx context.Context, client *http.Client, path string, fields url.Values) (gitHubDeviceResponse, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://github.com"+path, strings.NewReader(fields.Encode()))
	if err != nil {
		return gitHubDeviceResponse{}, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return gitHubDeviceResponse{}, ctx.Err()
		}
		return gitHubDeviceResponse{}, errors.New("could not reach GitHub sign-in")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return gitHubDeviceResponse{}, errors.New("GitHub rejected the device sign-in request")
	}
	const responseLimit = 16 * 1024 // Device flow returns a small JSON credential envelope.
	wire, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	if err != nil || len(wire) > responseLimit {
		return gitHubDeviceResponse{}, errors.New("could not read the GitHub sign-in response")
	}
	var result gitHubDeviceResponse
	if json.Unmarshal(wire, &result) != nil {
		return gitHubDeviceResponse{}, errors.New("GitHub returned an unreadable sign-in response")
	}
	return result, nil
}
