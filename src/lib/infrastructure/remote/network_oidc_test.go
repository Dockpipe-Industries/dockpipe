package remote

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	jose "github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

const oidcTestClientID = "dockpipe-test"

type oidcTestExchange struct {
	form  url.Values
	reply chan oidcTestToken
}

type oidcTestToken struct {
	value string
	sent  chan error
}

func awaitOIDCTestExchange(t *testing.T, exchanges <-chan oidcTestExchange, code string) oidcTestExchange {
	t.Helper()

	select {
	case exchange := <-exchanges:
		if exchange.form.Get("code") != code {
			t.Fatalf("provider received a different authorization code: %v", exchange.form)
		}
		return exchange
	case <-time.After(2 * time.Second):
		t.Fatal("provider did not receive a token exchange")
		return oidcTestExchange{}
	}
}

func respondOIDCTestExchange(t *testing.T, exchange oidcTestExchange, idToken string) {
	t.Helper()

	sent := make(chan error, 1)
	exchange.reply <- oidcTestToken{value: idToken, sent: sent}
	select {
	case err := <-sent:
		if err != nil {
			t.Fatalf("provider could not send the test ID token: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("provider timed out before sending the test ID token")
	}
}

func newOIDCTestProvider(t *testing.T, authorizationQuery string) (*httptest.Server, jose.Signer, <-chan oidcTestExchange) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}

	exchanges := make(chan oidcTestExchange, 1)
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			issuer := "https://" + r.Host
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": issuer, "authorization_endpoint": issuer + "/authorize" + authorizationQuery,
				"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
				"code_challenge_methods_supported":      []string{"S256"},
				"response_types_supported":              []string{"code"},
				"token_endpoint_auth_methods_supported": []string{"none"},
				"id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/keys":
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey}}})
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "invalid form", http.StatusBadRequest)
				return
			}
			exchange := oidcTestExchange{form: r.PostForm, reply: make(chan oidcTestToken, 1)}
			select {
			case exchanges <- exchange:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				http.Error(w, "unexpected token exchange", http.StatusBadRequest)
				return
			}
			select {
			case token := <-exchange.reply:
				token.sent <- json.NewEncoder(w).Encode(map[string]string{
					"access_token": "test-access-token", "token_type": "Bearer", "id_token": token.value,
				})
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				http.Error(w, "unexpected token exchange", http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)
	return provider, signer, exchanges
}

func TestNetworkOIDCVerifiesCodeAndProviderClaims(t *testing.T) {
	const clientID = oidcTestClientID
	provider, signer, exchanges := newOIDCTestProvider(t, "")
	issuer := provider.URL

	ctx := context.Background()
	connector, err := NewNetworkOIDC(ctx, NetworkOIDCConfig{
		Issuer: issuer, ClientID: clientID, RedirectURI: issuer + "/callback",
	}, provider.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		change    func(map[string]any)
		tamperJWS bool
	}{
		{name: "verified"},
		{name: "wrong nonce", change: func(claims map[string]any) { claims["nonce"] = "wrong" }},
		{name: "wrong audience", change: func(claims map[string]any) { claims["aud"] = "another-client" }},
		{name: "untrusted additional audience", change: func(claims map[string]any) {
			claims["aud"] = []string{clientID, "another-client"}
			claims["azp"] = clientID
		}},
		{name: "wrong issuer", change: func(claims map[string]any) { claims["iss"] = issuer + "/another" }},
		{name: "expired", change: func(claims map[string]any) { claims["exp"] = time.Now().Add(-time.Hour).Unix() }},
		{name: "wrong authorized party", change: func(claims map[string]any) { claims["azp"] = "another-client" }},
		{name: "invalid signature", tamperJWS: true},
	}
	for _, test := range cases {
		if !t.Run(test.name, func(t *testing.T) {
			state := Hash("test-oidc-transaction")
			authorization, signIn, err := connector.newAuthorization(state)
			if err != nil {
				t.Fatal(err)
			}
			address, err := url.Parse(authorization)
			if err != nil {
				t.Fatal(err)
			}
			query := address.Query()
			if query.Get("scope") != "openid" || query.Get("code_challenge_method") != "S256" ||
				query.Get("nonce") == "" || query.Get("state") != state {
				t.Fatal("authorization URL is missing required OIDC parameters")
			}

			now := time.Now()
			claims := map[string]any{
				"iss": issuer, "sub": "test-user", "aud": clientID, "nonce": query.Get("nonce"),
				"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
				"email": "owner@example.invalid", "role": "admin",
			}
			if test.change != nil {
				test.change(claims)
			}
			payload, err := json.Marshal(claims)
			if err != nil {
				t.Fatal(err)
			}
			object, err := signer.Sign(payload)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := object.CompactSerialize()
			if err != nil {
				t.Fatal(err)
			}
			if test.tamperJWS {
				encodedHeader, payloadAndSignature, _ := strings.Cut(raw, ".")
				encodedClaims, signature, _ := strings.Cut(payloadAndSignature, ".")
				decoded, err := base64.RawURLEncoding.DecodeString(signature)
				if err != nil {
					t.Fatal(err)
				}
				decoded[0] ^= 1
				raw = encodedHeader + "." + encodedClaims + "." + base64.RawURLEncoding.EncodeToString(decoded)
			}
			type verification struct {
				identity contract.NetworkUserIdentity
				err      error
			}
			verified := make(chan verification, 1)
			go func() {
				identity, err := connector.verifyCode(t.Context(), signIn, "code")
				verified <- verification{identity: identity, err: err}
			}()
			exchange := awaitOIDCTestExchange(t, exchanges, "code")
			respondOIDCTestExchange(t, exchange, raw)

			result := <-verified
			if test.change == nil && !test.tamperJWS {
				if result.err != nil || result.identity.Issuer != issuer || result.identity.Subject != "test-user" {
					t.Fatalf("verified login returned %+v, %v", result.identity, result.err)
				}
			} else if result.err == nil || result.identity.Subject != "" {
				t.Fatalf("invalid login returned %+v, %v", result.identity, result.err)
			}

			request := exchange.form
			digest := sha256.Sum256([]byte(request.Get("code_verifier")))
			if request.Get("client_id") != clientID || request.Get("redirect_uri") != issuer+"/callback" ||
				base64.RawURLEncoding.EncodeToString(digest[:]) != query.Get("code_challenge") {
				t.Fatalf("token exchange did not match the authorization request: %v", request)
			}
		}) {
			return
		}
	}
}

func TestNetworkOIDCAuthorizationEndpointRequiresQueryCallback(t *testing.T) {
	for _, check := range []struct {
		query    string
		accepted bool
	}{
		{"", true},
		{"?response_mode=query&provider_setting=enabled", true},
		{"?response_mode=form_post", false},
		{"?response_mode=fragment", false},
		{"?response_mode=query&response_mode=form_post", false},
		{"?client_id=provider-client", false},
		{"?response_type=code", false},
		{"?redirect_uri=https://provider.example/other", false},
		{"?scope=openid", false},
		{"?state=provider-state", false},
		{"?nonce=provider-nonce", false},
		{"?code_challenge=provider-challenge", false},
		{"?code_challenge_method=plain", false},
	} {
		t.Run(check.query, func(t *testing.T) {
			provider, _, _ := newOIDCTestProvider(t, check.query)
			config := NetworkOIDCConfig{Issuer: provider.URL, ClientID: oidcTestClientID, RedirectURI: provider.URL + "/callback"}
			_, err := NewNetworkOIDC(t.Context(), config, provider.Client().Transport)
			if (err == nil) != check.accepted {
				t.Fatalf("authorization endpoint query %q produced %v", check.query, err)
			}
		})
	}
}

func TestNetworkOIDCDiscoveryRequiresCompatibleTokenAuthAndResponseMode(t *testing.T) {
	for _, fixture := range []struct {
		name       string
		secret     string
		methods    []string
		modes      []string
		tokenQuery string
		wantStyle  oauth2.AuthStyle
	}{
		{name: "default rejects public client"},
		{name: "default accepts client secret basic", secret: "test-secret", wantStyle: oauth2.AuthStyleInHeader},
		{name: "explicit none and omitted response modes", methods: []string{"none"}, wantStyle: oauth2.AuthStyleInParams},
		{name: "explicit none and query", methods: []string{"none"}, modes: []string{"query"}, wantStyle: oauth2.AuthStyleInParams},
		{name: "form POST only", methods: []string{"none"}, modes: []string{"form_post"}},
		{name: "empty response modes", methods: []string{"none"}, modes: []string{}},
		{name: "unsupported token auth", secret: "test-secret", methods: []string{"private_key_jwt"}},
		{name: "provider token query is preserved", methods: []string{"none"}, tokenQuery: "?provider_setting=enabled", wantStyle: oauth2.AuthStyleInParams},
		{name: "duplicate grant type", methods: []string{"none"}, tokenQuery: "?grant_type=authorization_code"},
		{name: "encoded duplicate code", methods: []string{"none"}, tokenQuery: "?co%64e=synthetic"},
		{name: "duplicate redirect", methods: []string{"none"}, tokenQuery: "?redirect_uri=https://callback.example"},
		{name: "duplicate verifier", methods: []string{"none"}, tokenQuery: "?code_verifier=synthetic"},
		{name: "duplicate client ID", methods: []string{"none"}, tokenQuery: "?client_id=synthetic"},
		{name: "duplicate client secret", secret: "test-secret", tokenQuery: "?client_secret=synthetic"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				issuer := "https://" + r.Host
				metadata := map[string]any{
					"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token" + fixture.tokenQuery,
					"jwks_uri": issuer + "/keys", "response_types_supported": []string{"code"},
				}
				if fixture.methods != nil {
					metadata["token_endpoint_auth_methods_supported"] = fixture.methods
				}
				if fixture.modes != nil {
					metadata["response_modes_supported"] = fixture.modes
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(metadata)
			}))
			defer server.Close()

			config := NetworkOIDCConfig{Issuer: server.URL, ClientID: oidcTestClientID, ClientSecret: fixture.secret, RedirectURI: server.URL + "/callback"}
			connector, err := NewNetworkOIDC(t.Context(), config, server.Client().Transport)
			if fixture.wantStyle == oauth2.AuthStyleAutoDetect {
				if err == nil || connector != nil {
					t.Fatal("invalid provider capabilities were accepted")
				}
			} else if err != nil || connector.oauth.Endpoint.AuthStyle != fixture.wantStyle {
				t.Fatalf("expected token auth style %d, setup returned %v", fixture.wantStyle, err)
			} else if connector.oauth.Endpoint.TokenURL != server.URL+"/token"+fixture.tokenQuery {
				t.Fatal("discovery modified unrelated token endpoint query settings")
			}
		})
	}
}
