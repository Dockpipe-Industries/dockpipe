package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"

	jose "github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

type builtinOIDCFixture struct {
	provider  *BuiltinOIDC
	connector *NetworkOIDC
	identity  contract.NetworkUserIdentity
}

func newBuiltinOIDCFixture(t *testing.T) builtinOIDCFixture {
	t.Helper()

	config := NetworkOIDCConfig{
		Issuer: "https://login.example.invalid/id", ClientID: "dockpipe-public",
		RedirectURI: "https://login.example.invalid" + ScopedBuiltinOIDCCallbackPath,
	}
	provider, err := NewBuiltinOIDC(filepath.Join(t.TempDir(), "broker"), config)
	if err != nil {
		t.Fatal(err)
	}
	connector, err := provider.Connector(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return builtinOIDCFixture{provider: provider, connector: connector, identity: contract.NetworkUserIdentity{Issuer: config.Issuer, Subject: "broker-member"}}
}

func (f builtinOIDCFixture) authorization(t *testing.T, state string) (*url.URL, oidcSignIn) {
	t.Helper()

	raw, signIn, err := f.connector.newAuthorization(state)
	if err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return address, signIn
}

func serveBuiltinAuthorization(provider *BuiltinOIDC, address *url.URL) *httptest.ResponseRecorder {
	result := httptest.NewRecorder()
	provider.ServeHTTP(result, httptest.NewRequest(http.MethodGet, address.String(), nil))
	return result
}

func (f builtinOIDCFixture) code(t *testing.T, address *url.URL) string {
	t.Helper()

	response := serveBuiltinAuthorization(f.provider, address)
	if response.Code != http.StatusFound {
		t.Fatalf("expected authorization redirect, got HTTP %d", response.Code)
	}
	callback, err := url.Parse(response.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	query := callback.Query()
	callback.RawQuery = ""
	if callback.String() != f.provider.config.RedirectURI || query.Get("state") != address.Query().Get("state") || query.Get("code") == "" {
		t.Fatal("authorization redirect did not bind callback and state")
	}
	return query.Get("code")
}

func TestBuiltinOIDCRequiresExactHardwareApprovedAuthorization(t *testing.T) {
	f := newBuiltinOIDCFixture(t)
	address, signIn := f.authorization(t, Hash("first state"))

	if result := serveBuiltinAuthorization(f.provider, address); result.Code != http.StatusForbidden {
		t.Fatalf("approval-free authorization returned HTTP %d", result.Code)
	}
	if err := f.provider.Approve(address.String(), contract.NetworkUserIdentity{Issuer: "https://other.example.invalid", Subject: f.identity.Subject}); err == nil {
		t.Fatal("accepted another issuer's identity")
	}
	if err := f.provider.Approve(address.String(), f.identity); err != nil {
		t.Fatal(err)
	}
	if err := f.provider.Approve(address.String(), f.identity); err == nil {
		t.Fatal("accepted duplicate approval")
	}

	for _, test := range []struct {
		field, value string
		malformed    bool
	}{
		{"state", Hash("other"), false}, {"nonce", Hash("other"), false},
		{"code_challenge", oauth2.S256ChallengeFromVerifier("other verifier"), false},
		{"client_id", "different client", true}, {"redirect_uri", "https://different.invalid", true},
		{"scope", "profile", true}, {"response_type", "token", true}, {"code_challenge_method", "plain", true},
	} {
		t.Run(test.field, func(t *testing.T) {
			modified := *address
			query := modified.Query()
			query.Set(test.field, test.value)
			modified.RawQuery = query.Encode()
			response := serveBuiltinAuthorization(f.provider, &modified)
			expected := http.StatusForbidden
			if test.malformed {
				expected = http.StatusBadRequest
			}
			if response.Code != expected || response.Header().Get("Location") != "" {
				t.Fatalf("changed authorization parameter returned HTTP %d", response.Code)
			}
		})
	}
	duplicate := *address
	duplicate.RawQuery += "&state=another"
	if response := serveBuiltinAuthorization(f.provider, &duplicate); response.Code != http.StatusBadRequest {
		t.Fatal("accepted duplicate state")
	}

	code := f.code(t, address)
	if response := serveBuiltinAuthorization(f.provider, address); response.Code != http.StatusForbidden {
		t.Fatal("replayed browser authorization")
	}

	form := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {f.provider.config.ClientID},
		"redirect_uri": {"https://different.invalid"}, "code": {code}, "code_verifier": {signIn.verifier},
	}
	request := httptest.NewRequest(http.MethodPost, f.provider.endpointBase+"/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	result := httptest.NewRecorder()
	f.provider.ServeHTTP(result, request)
	if result.Code != http.StatusBadRequest || !strings.Contains(result.Body.String(), "invalid_request") {
		t.Fatalf("changed token redirect returned HTTP %d", result.Code)
	}

	wrong := signIn
	wrong.verifier = oauth2.GenerateVerifier()
	if _, err := f.connector.verifyCode(context.Background(), wrong, code); err == nil {
		t.Fatal("exchanged code using another verifier")
	}
	identity, err := f.connector.verifyCode(context.Background(), signIn, code)
	if err != nil || identity != f.identity {
		t.Fatalf("verified built-in sign-in returned %v, %v", identity, err)
	}
	if _, err := f.connector.verifyCode(context.Background(), signIn, code); err == nil {
		t.Fatal("replayed exchanged code")
	}
}

func TestBuiltinOIDCCancelAndExpiry(t *testing.T) {
	f := newBuiltinOIDCFixture(t)

	for _, stage := range []string{"approval", "code"} {
		for _, outcome := range []string{"cancelled", "expired"} {
			t.Run(stage+" "+outcome, func(t *testing.T) {
				state := Hash(stage + outcome)
				address, signIn := f.authorization(t, state)
				if err := f.provider.Approve(address.String(), f.identity); err != nil {
					t.Fatal(err)
				}

				var code string
				if stage == "code" {
					code = f.code(t, address)
				}
				if outcome == "cancelled" {
					f.provider.Cancel(state)
				} else {
					grants, key := f.provider.approvals, state
					if stage == "code" {
						grants, key = f.provider.codes, Hash(code)
					}
					grant := grants[key]
					grant.expires = time.Now().Add(-time.Second)
					grants[key] = grant
				}

				if stage == "code" {
					if _, err := f.connector.verifyCode(context.Background(), signIn, code); err == nil {
						t.Fatal("exchanged invalid code")
					}
				} else if response := serveBuiltinAuthorization(f.provider, address); response.Code != http.StatusForbidden {
					t.Fatal("issued code for invalid approval")
				}
			})
		}
	}
}

func TestBuiltinOIDCConcurrentIssuerKeyPublicationAndRestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "broker")
	config := NetworkOIDCConfig{Issuer: "https://broker.invalid", ClientID: "dockpipe", RedirectURI: "https://broker.invalid" + ScopedBuiltinOIDCCallbackPath}
	const starts = 4
	var wg sync.WaitGroup
	var providers [starts]*BuiltinOIDC
	var failures [starts]error
	for i := range starts {
		wg.Go(func() {
			providers[i], failures[i] = NewBuiltinOIDC(root, config)
		})
	}
	wg.Wait()

	var keyID string
	for i, provider := range providers {
		if failures[i] != nil {
			t.Fatal(failures[i])
		}
		response := httptest.NewRecorder()
		provider.ServeHTTP(response, httptest.NewRequest(http.MethodGet, config.Issuer+"/jwks", nil))
		var keys jose.JSONWebKeySet
		if err := json.Unmarshal(response.Body.Bytes(), &keys); err != nil || len(keys.Keys) != 1 || !keys.Keys[0].IsPublic() {
			t.Fatal("JWKS must contain one public signing key")
		}
		if i == 0 {
			keyID = keys.Keys[0].KeyID
		}
		if keys.Keys[0].KeyID != keyID || keyID == "" {
			t.Fatal("concurrent starts selected different signing keys")
		}
	}

	original := providers[0]
	connector, err := original.Connector(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f := builtinOIDCFixture{provider: original, connector: connector, identity: contract.NetworkUserIdentity{Issuer: config.Issuer, Subject: "member"}}
	address, signIn := f.authorization(t, Hash("before restart"))
	if err := original.Approve(address.String(), f.identity); err != nil {
		t.Fatal(err)
	}
	code := f.code(t, address)
	pending, _ := f.authorization(t, Hash("pending across restart"))
	if err := original.Approve(pending.String(), f.identity); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBuiltinOIDC(root, config)
	if err != nil || restarted.public.KeyID != keyID {
		t.Fatalf("restart lost signing key: %v", err)
	}
	newConnector, err := restarted.Connector(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newConnector.verifyCode(context.Background(), signIn, code); err == nil {
		t.Fatal("authorization code survived restart")
	}
	if response := serveBuiltinAuthorization(restarted, pending); response.Code != http.StatusForbidden {
		t.Fatal("pending approval survived restart")
	}

	second := config
	second.Issuer += "/separate"
	separate, err := NewBuiltinOIDC(root, second)
	if err != nil || separate.public.KeyID == keyID {
		t.Fatalf("distinct issuers shared a signing key: %v", err)
	}
	keyPath := filepath.Join(root, "oidc-signing-"+Hash(config.Issuer)+".json")
	if err := os.WriteFile(keyPath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBuiltinOIDC(root, config); err == nil {
		t.Fatal("replaced a corrupt signing key")
	}
}

func TestBuiltinOIDCConnectorRejectsOtherDestinations(t *testing.T) {
	f := newBuiltinOIDCFixture(t)
	for _, endpoint := range []string{f.provider.endpointBase + "/authorize", f.provider.endpointBase + "/jwks?other=true", "https://another.invalid/id/token"} {
		request := httptest.NewRequest(http.MethodGet, endpoint, nil)
		if _, err := (builtinOIDCTransport{f.provider}).RoundTrip(request); err == nil {
			t.Fatal("connector accepted an unregistered backchannel URL")
		}
	}
}

func TestBuiltinOIDCRegistrationRejectsInvalidConfiguration(t *testing.T) {
	config := NetworkOIDCConfig{
		Issuer: "https://broker.invalid/identity", ClientID: "dockpipe",
		RedirectURI: "https://broker.invalid" + ScopedBuiltinOIDCCallbackPath,
	}
	for _, change := range []struct {
		name   string
		modify func(*NetworkOIDCConfig)
	}{
		{"issuer query", func(c *NetworkOIDCConfig) { c.Issuer += "?tenant=other" }},
		{"issuer dot segment", func(c *NetworkOIDCConfig) { c.Issuer += "/../other" }},
		{"issuer double slash", func(c *NetworkOIDCConfig) { c.Issuer += "//" }},
		{"cross-origin callback", func(c *NetworkOIDCConfig) { c.RedirectURI = "https://other.invalid" + ScopedBuiltinOIDCCallbackPath }},
		{"external callback", func(c *NetworkOIDCConfig) { c.RedirectURI = "https://broker.invalid" + ScopedOIDCCallbackPath }},
		{"private client", func(c *NetworkOIDCConfig) { c.ClientSecret = "configured" }},
		{"missing public client", func(c *NetworkOIDCConfig) { c.ClientID = "" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			invalid := config
			change.modify(&invalid)

			root := filepath.Join(t.TempDir(), "broker")
			if _, err := NewBuiltinOIDC(root, invalid); err == nil {
				t.Fatal("accepted invalid built-in OIDC configuration")
			}
			if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatal("invalid registration touched signing state")
			}
		})
	}
}

func TestBuiltinOIDCBoundsUnexpiredApprovalsAndCodes(t *testing.T) {
	f := newBuiltinOIDCFixture(t)
	for i := 0; i < maxOIDCSignIns; i++ {
		address, _ := f.authorization(t, strconv.Itoa(i))
		if err := f.provider.Approve(address.String(), f.identity); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			_ = f.code(t, address)
		}
	}

	next, _ := f.authorization(t, "next")
	if err := f.provider.Approve(next.String(), f.identity); err == nil {
		t.Fatal("accepted an approval beyond combined code and approval capacity")
	}

	for code, grant := range f.provider.codes {
		grant.expires = time.Now().Add(-time.Second)
		f.provider.codes[code] = grant
		break
	}
	if err := f.provider.Approve(next.String(), f.identity); err != nil {
		t.Fatal("did not reclaim capacity from expired code")
	}
}
