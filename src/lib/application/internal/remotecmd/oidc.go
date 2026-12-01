package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

type brokerOIDCSettings struct {
	Issuer          string `json:"issuer"`
	ClientID        string `json:"client_id"`
	RedirectURI     string `json:"redirect_uri"`
	ClientSecretEnv string `json:"client_secret_env,omitempty"`
}

type builtinOIDCSettings struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
}

func configureBrokerOIDC(ctx context.Context, root string, broker *remoteio.Broker) error {
	builtinIssuer, err := configureBuiltinOIDC(ctx, root, broker)
	if err != nil {
		return err
	}

	var settings brokerOIDCSettings
	if err := remoteio.ReadPrivate(filepath.Join(root, "oidc.json"), &settings); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return errors.New("could not read the broker's private OIDC settings")
	}

	redirect, err := url.Parse(settings.RedirectURI)
	if err != nil || redirect.EscapedPath() != remoteio.ScopedOIDCCallbackPath || redirect.ForceQuery || redirect.RawQuery != "" {
		return errors.New("OIDC redirect URI must point to the broker's callback path without a query")
	}

	config := remoteio.NetworkOIDCConfig{
		Issuer:      settings.Issuer,
		ClientID:    settings.ClientID,
		RedirectURI: settings.RedirectURI,
	}
	if settings.ClientSecretEnv != "" {
		config.ClientSecret = os.Getenv(settings.ClientSecretEnv)
		if config.ClientSecret == "" {
			return errors.New("the broker's referenced OIDC client secret is unavailable")
		}
	}
	if err := config.Validate(); err != nil {
		return err
	}

	if config.Issuer == builtinIssuer {
		return errors.New("built-in and external OIDC issuers must be distinct")
	}

	go func() {
		err := connectBrokerOIDC(ctx, broker, config, nil, time.Second)
		if err != nil && ctx.Err() == nil {
			log.Printf("External OIDC sign-in is unavailable: %v", err)
		}
	}()
	return nil
}

func connectBrokerOIDC(ctx context.Context, broker *remoteio.Broker, config remoteio.NetworkOIDCConfig, transport http.RoundTripper, delay time.Duration) error {
	previousFailure := ""
	for {
		connector, err := remoteio.NewNetworkOIDC(ctx, config, transport)
		if err == nil {
			return broker.SetNetworkOIDC(connector)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if message := err.Error(); message != previousFailure {
			log.Printf("External OIDC discovery failed; retrying: %s", message)
			previousFailure = message
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
			delay = min(2*delay, time.Minute)
		}
	}
}

func configureBuiltinOIDC(ctx context.Context, root string, broker *remoteio.Broker) (string, error) {
	var settings builtinOIDCSettings
	if err := remoteio.ReadPrivate(filepath.Join(root, "oidc-issuer.json"), &settings); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", errors.New("could not read the broker's private built-in OIDC issuer settings")
	}

	issuer, err := url.Parse(settings.Issuer)
	if err != nil {
		return "", errors.New("invalid built-in OIDC issuer")
	}

	redirect := url.URL{Scheme: issuer.Scheme, Host: issuer.Host, Path: remoteio.ScopedBuiltinOIDCCallbackPath}
	provider, err := remoteio.NewBuiltinOIDC(root, remoteio.NetworkOIDCConfig{
		Issuer:      settings.Issuer,
		ClientID:    settings.ClientID,
		RedirectURI: redirect.String(),
	})
	if err != nil {
		return "", err
	}

	connector, err := provider.Connector(ctx)
	if err != nil {
		return "", err
	}
	return provider.Issuer(), broker.SetBuiltinOIDC(provider, connector)
}

func writeOIDCBrowserPrompt(ctx context.Context, link *url.URL, output, instructions io.Writer) error {
	if ctx.Value(hardwareInteractionModeKey{}) != "gui" {
		_, err := fmt.Fprintf(instructions, "Open this link in your browser to sign in to the network:\n%s\nWaiting for browser sign-in…\n", link)
		return err
	}

	return json.NewEncoder(output).Encode(struct {
		Event string `json:"event"`
		URL   string `json:"url"`
	}{Event: "oidc-browser-sign-in", URL: link.String()})
}

func signInScopedOIDC(ctx context.Context, client *remoteio.Client) (remoteio.ScopedSession, error) {
	var start remoteio.ScopedOIDCStart
	if err := client.Call(ctx, remoteio.ScopedOIDCBeginPath, struct{}{}, &start); err != nil {
		return remoteio.ScopedSession{}, err
	}
	link, err := url.Parse(start.AuthorizationURL)
	now := time.Now()
	if err != nil || link.Scheme != "https" || link.Hostname() == "" || link.User != nil ||
		len(start.AuthorizationURL) > 8192 || len(start.ID) != 64 || !now.Before(start.ExpiresAt) {
		return remoteio.ScopedSession{}, errors.New("the broker returned an invalid browser sign-in request")
	}

	deadline := now.Add(5 * time.Minute)
	if start.ExpiresAt.Before(deadline) {
		deadline = start.ExpiresAt
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	if start.KeyChallenge != nil {
		if err := confirmBuiltinOIDC(ctx, client, start); err != nil {
			return remoteio.ScopedSession{}, err
		}
	}
	if err := writeOIDCBrowserPrompt(ctx, link, os.Stdout, os.Stderr); err != nil {
		return remoteio.ScopedSession{}, err
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	request := remoteio.ScopedOIDCRedemption{ID: start.ID}
	for {
		var result remoteio.ScopedOIDCResult
		if err := client.Call(ctx, remoteio.ScopedOIDCRedeemPath, request, &result); err != nil {
			return remoteio.ScopedSession{}, err
		}
		if result.Session != nil && !result.Pending && result.Session.User != nil &&
			result.Session.User.Validate() == nil && result.Session.User.Issuer != contract.HardwareKeyUserIssuer &&
			!result.Session.ExpiresAt.IsZero() {
			if start.KeyChallenge != nil && *result.Session.User != *start.KeyChallenge.User {
				return remoteio.ScopedSession{}, errors.New("the broker returned a different user after sign-in")
			}
			return *result.Session, nil
		}
		if !result.Pending || result.Session != nil {
			return remoteio.ScopedSession{}, errors.New("the broker returned an invalid OIDC sign-in result")
		}

		select {
		case <-ctx.Done():
			return remoteio.ScopedSession{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func confirmBuiltinOIDC(ctx context.Context, client *remoteio.Client, start remoteio.ScopedOIDCStart) error {
	challenge := start.KeyChallenge
	if challenge.User == nil || challenge.User.Validate() != nil || challenge.User.CredentialFingerprint == "" ||
		len(challenge.ID) != 64 || len(challenge.Options) == 0 {
		return errors.New("invalid built-in sign-in challenge")
	}

	begin := func() (hardwareCeremonyOptions, error) {
		return hardwareCeremonyOptions{
			Title: "Sign in with Dockpipe", Kind: "get", Options: challenge.Options,
			Details: fmt.Sprintf("Account: %s (%s)\nNetwork: %s", challenge.User.Subject, challenge.User.Role, challenge.User.Issuer),
		}, nil
	}
	finish := func(response []byte) (bool, error) {
		request := remoteio.ScopedOIDCAuthorization{
			ID:        start.ID,
			Assertion: contract.NetworkKeyAssertion{ChallengeID: challenge.ID, Response: json.RawMessage(response)},
		}
		return false, client.Call(ctx, remoteio.ScopedOIDCAuthorizePath, request, nil)
	}
	return runHardwareCeremony(ctx, begin, finish)
}
