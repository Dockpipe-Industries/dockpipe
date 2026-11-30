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

	jose "github.com/go-jose/go-jose/v4"
)

const oidcTestClientID = "dockpipe-test"

func newOIDCTestProvider(t *testing.T) (*httptest.Server, jose.Signer, chan url.Values, chan string) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}

	requests := make(chan url.Values, 1)
	replies := make(chan string, 1)
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			issuer := "https://" + r.Host
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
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
			select {
			case requests <- r.PostForm:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				http.Error(w, "unexpected token exchange", http.StatusBadRequest)
				return
			}
			select {
			case raw := <-replies:
				_ = json.NewEncoder(w).Encode(map[string]string{
					"access_token": "test-access-token", "token_type": "Bearer", "id_token": raw,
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
	return provider, signer, requests, replies
}

func TestNetworkOIDCVerifiesCodeAndProviderClaims(t *testing.T) {
	const clientID = oidcTestClientID
	provider, signer, requests, replies := newOIDCTestProvider(t)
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
			replies <- raw

			identity, err := connector.verifyCode(ctx, signIn, "code")
			if test.change == nil && !test.tamperJWS {
				if err != nil || identity.Issuer != issuer || identity.Subject != "test-user" {
					t.Fatalf("verified login returned %+v, %v", identity, err)
				}
			} else if err == nil || identity.Subject != "" {
				t.Fatalf("invalid login returned %+v, %v", identity, err)
			}
			select {
			case request := <-requests:
				digest := sha256.Sum256([]byte(request.Get("code_verifier")))
				if request.Get("code") != "code" || request.Get("client_id") != clientID ||
					request.Get("redirect_uri") != issuer+"/callback" ||
					base64.RawURLEncoding.EncodeToString(digest[:]) != query.Get("code_challenge") {
					t.Fatalf("token exchange did not match the authorization request: %v", request)
				}
			default:
				t.Fatal("provider did not receive a token exchange")
			}
		}) {
			return
		}
	}
}
