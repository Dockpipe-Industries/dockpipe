package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	oidcSignInLifetime = 5 * time.Minute
	maxOIDCSignIns     = 128
	// Discovery, token responses and signing keys fit in one MiB each.
	maxOIDCProviderResponse = 1 << 20
)

// NetworkOIDCConfig is supplied by the broker operator. Callback requests
// must never supply issuer discovery URLs or client credentials.
type NetworkOIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURI  string
}

// NetworkOIDC verifies external sign-ins. The broker remains responsible for
// device authentication, membership, session issuance, and privileged actions.
type NetworkOIDC struct {
	issuer   string
	client   *http.Client
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
}

type oidcSignIn struct {
	nonce    string
	verifier string
	expires  time.Time
}

type oidcProviderTransport struct {
	http.RoundTripper
}

func (t oidcProviderTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.RoundTripper.RoundTrip(request)
	if err != nil {
		return nil, errors.Join(ErrOIDCProviderUnavailable, err)
	}
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusRequestTimeout || response.StatusCode >= 500 {
		return nil, errors.Join(ErrOIDCProviderUnavailable, response.Body.Close())
	}

	response.Body = http.MaxBytesReader(nil, response.Body, maxOIDCProviderResponse)
	if response.StatusCode == http.StatusOK && strings.HasSuffix(request.URL.Path, "/.well-known/openid-configuration") {
		// go-oidc flattens body read errors into strings. Preserve a broken
		// transfer as retryable before handing completed metadata to its parser.
		defer response.Body.Close()
		metadata, err := io.ReadAll(response.Body)
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				return nil, err
			}
			return nil, errors.Join(ErrOIDCProviderUnavailable, err)
		}
		response.Body = io.NopCloser(bytes.NewReader(metadata))
	}
	return response, nil
}

func (config NetworkOIDCConfig) Validate() error {
	issuer := contract.NetworkUserIdentity{Issuer: config.Issuer, Subject: "validation"}
	if issuer.Validate() != nil || !validOIDCURL(config.Issuer) ||
		!validOIDCURL(config.RedirectURI) || strings.TrimSpace(config.ClientID) == "" {
		return errors.New("OIDC requires an HTTPS issuer, HTTPS redirect URI, and client ID")
	}

	return nil
}

var ErrOIDCProviderUnavailable = errors.New("OIDC provider is unavailable")

func NewNetworkOIDC(ctx context.Context, config NetworkOIDCConfig, transport http.RoundTripper) (*NetworkOIDC, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := &http.Client{
		Transport: oidcProviderTransport{transport},
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), config.Issuer)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrOIDCProviderUnavailable) || errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrOIDCProviderUnavailable
		}
		return nil, errors.New("invalid OIDC discovery response")
	}

	var metadata struct {
		JWKS                  string   `json:"jwks_uri"`
		PKCE                  []string `json:"code_challenge_methods_supported"`
		TokenEndpointAuth     []string `json:"token_endpoint_auth_methods_supported"`
		AuthorizationResponse []string `json:"response_types_supported"`
		ResponseModes         []string `json:"response_modes_supported"`
	}
	endpoint := provider.Endpoint()
	if provider.Claims(&metadata) != nil || !validOIDCURL(endpoint.AuthURL) ||
		!validOIDCURL(endpoint.TokenURL) || !validOIDCURL(metadata.JWKS) {
		return nil, errors.New("OIDC discovery must supply HTTPS authorization, token and key endpoints")
	}
	authorizationURL, _ := url.Parse(endpoint.AuthURL)
	parameters, err := url.ParseQuery(authorizationURL.RawQuery)
	mode, specified := parameters["response_mode"]
	if err != nil || specified && (len(mode) != 1 || mode[0] != "query") {
		return nil, errors.New("OIDC authorization endpoint must use a query callback")
	}
	for _, reserved := range []string{
		"client_id", "response_type", "redirect_uri", "scope", "state", "nonce", "code_challenge", "code_challenge_method",
	} {
		if _, exists := parameters[reserved]; exists {
			return nil, errors.New("OIDC authorization endpoint supplies a broker-controlled query parameter")
		}
	}
	tokenURL, _ := url.Parse(endpoint.TokenURL)
	tokenParameters, err := url.ParseQuery(tokenURL.RawQuery)
	if err != nil {
		return nil, errors.New("OIDC token endpoint supplies an invalid query")
	}
	for _, reserved := range []string{"grant_type", "code", "redirect_uri", "code_verifier", "client_id", "client_secret"} {
		if _, exists := tokenParameters[reserved]; exists {
			return nil, errors.New("OIDC token endpoint supplies a broker-controlled query parameter")
		}
	}

	if len(metadata.PKCE) > 0 && !slices.Contains(metadata.PKCE, "S256") {
		return nil, errors.New("OIDC provider must support S256 PKCE")
	}
	if len(metadata.AuthorizationResponse) > 0 && !slices.Contains(metadata.AuthorizationResponse, "code") {
		return nil, errors.New("OIDC provider must support authorization code flow")
	}

	if metadata.ResponseModes != nil && !slices.Contains(metadata.ResponseModes, "query") {
		return nil, errors.New("OIDC provider must support a query callback")
	}

	tokenEndpointAuth := metadata.TokenEndpointAuth
	if tokenEndpointAuth == nil {
		tokenEndpointAuth = []string{"client_secret_basic"}
	}
	switch {
	case config.ClientSecret == "":
		if !slices.Contains(tokenEndpointAuth, "none") {
			return nil, errors.New("OIDC provider does not advertise public clients")
		}
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	case slices.Contains(tokenEndpointAuth, "client_secret_basic"):
		endpoint.AuthStyle = oauth2.AuthStyleInHeader
	case slices.Contains(tokenEndpointAuth, "client_secret_post"):
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	default:
		return nil, errors.New("OIDC provider does not support client-secret authentication")
	}

	return &NetworkOIDC{
		issuer: config.Issuer,
		client: client,
		oauth: oauth2.Config{
			ClientID:     config.ClientID,
			ClientSecret: config.ClientSecret,
			Endpoint:     endpoint,
			RedirectURL:  config.RedirectURI,
			Scopes:       []string{oidc.ScopeOpenID},
		},
		verifier: provider.Verifier(&oidc.Config{ClientID: config.ClientID}),
	}, nil
}

func validOIDCURL(raw string) bool {
	address, err := url.Parse(raw)
	return err == nil && address.Scheme == "https" && address.Hostname() != "" &&
		address.User == nil && !strings.ContainsRune(raw, '#')
}

func (o *NetworkOIDC) newAuthorization(state string) (string, oidcSignIn, error) {
	var nonceBytes [32]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		return "", oidcSignIn{}, err
	}
	nonce := base64.RawURLEncoding.EncodeToString(nonceBytes[:])

	signIn := oidcSignIn{
		nonce:    nonce,
		verifier: oauth2.GenerateVerifier(),
		expires:  time.Now().Add(oidcSignInLifetime),
	}
	authorizationURL := o.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(signIn.verifier))
	return authorizationURL, signIn, nil
}

func (o *NetworkOIDC) verifyCode(ctx context.Context, signIn oidcSignIn, code string) (contract.NetworkUserIdentity, error) {
	var identity contract.NetworkUserIdentity
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, o.client), 20*time.Second)
	defer cancel()

	token, err := o.oauth.Exchange(ctx, code, oauth2.VerifierOption(signIn.verifier))
	if err != nil {
		return identity, errors.New("OIDC authorization code exchange failed")
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok || raw == "" {
		return identity, errors.New("OIDC response did not include an ID token")
	}

	verified, err := o.verifier.Verify(ctx, raw)
	if err != nil || verified.Issuer != o.issuer || verified.Nonce != signIn.nonce {
		return identity, errors.New("OIDC ID token verification failed")
	}
	if len(verified.Audience) != 1 || verified.Audience[0] != o.oauth.ClientID {
		return identity, errors.New("OIDC ID token has an untrusted audience")
	}
	var claims struct {
		AuthorizedParty string `json:"azp"`
	}
	if verified.Claims(&claims) != nil ||
		(claims.AuthorizedParty != "" && claims.AuthorizedParty != o.oauth.ClientID) {
		return identity, errors.New("OIDC ID token has an invalid authorized party")
	}

	identity = contract.NetworkUserIdentity{Issuer: verified.Issuer, Subject: verified.Subject}
	if err := identity.Validate(); err != nil {
		return contract.NetworkUserIdentity{}, err
	}
	return identity, nil
}
