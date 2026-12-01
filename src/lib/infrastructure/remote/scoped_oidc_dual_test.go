package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestScopedOIDCBuiltInAndExternalIssuersShareBroker(t *testing.T) {
	root, broker, owner, _ := testBroker(t)
	hardware := loadPairingHardware(t, broker)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	browserServer := httptest.NewTLSServer(broker)
	t.Cleanup(browserServer.Close)
	browser := *browserServer.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	browserGet := func(address string) (int, *url.URL) {
		t.Helper()

		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := browser.Do(request)
		if err != nil {
			t.Fatal("browser request failed")
		}
		defer response.Body.Close()

		if response.Header.Get("Location") == "" {
			return response.StatusCode, nil
		}
		location, err := response.Location()
		if err != nil {
			t.Fatal("browser received an invalid redirect")
		}
		return response.StatusCode, location
	}

	builtinCallback := browserServer.URL + ScopedBuiltinOIDCCallbackPath
	builtinSettings := NetworkOIDCConfig{
		Issuer: browserServer.URL, ClientID: oidcTestClientID, RedirectURI: builtinCallback,
	}
	builtin, err := NewBuiltinOIDC(root, builtinSettings)
	if err != nil {
		t.Fatal(err)
	}
	builtinConnector, err := builtin.Connector(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.SetBuiltinOIDC(builtin, builtinConnector); err != nil {
		t.Fatal(err)
	}

	external, signer, exchanges := newOIDCTestProvider(t, "")
	externalCallback := browserServer.URL + ScopedOIDCCallbackPath
	externalConnector, err := NewNetworkOIDC(ctx, NetworkOIDCConfig{
		Issuer: external.URL, ClientID: oidcTestClientID, RedirectURI: externalCallback,
	}, external.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.SetNetworkOIDC(externalConnector); err != nil {
		t.Fatal(err)
	}

	builtinClient, externalClient := dualOIDCEnrollments(t, ctx, broker, owner)
	const subject = "shared-subject"
	var fingerprints []string
	if err := owner.Call(ctx, contract.NetworkUserKeysPath, struct{}{}, &fingerprints); err != nil || len(fingerprints) != 1 {
		t.Fatalf("cannot find the registered hardware key: %v", err)
	}
	builtinUser := contract.NetworkMembership{
		NetworkUserIdentity:   contract.NetworkUserIdentity{Issuer: builtinSettings.Issuer, Subject: subject},
		Role:                  contract.NetworkRoleAdmin,
		CredentialFingerprint: fingerprints[0],
	}
	externalUser := contract.NetworkMembership{
		NetworkUserIdentity: contract.NetworkUserIdentity{Issuer: external.URL, Subject: subject},
		Role:                contract.NetworkRoleMember,
	}
	for _, enrollment := range []struct {
		client *Client
		user   contract.NetworkMembership
	}{
		{builtinClient, builtinUser},
		{externalClient, externalUser},
	} {
		changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserSetPath, enrollment.user, nil)
		changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserBindPath, contract.NetworkUserBinding{
			NetworkUserIdentity: enrollment.user.NetworkUserIdentity, ClientKey: enrollment.client.Identity.PublicKey,
		}, nil)
	}

	begin := func(client *Client, issuer, redirectURI string) (ScopedOIDCStart, url.Values) {
		t.Helper()

		var start ScopedOIDCStart
		if err := client.Call(ctx, ScopedOIDCBeginPath, struct{}{}, &start); err != nil {
			t.Fatal(err)
		}
		address, err := url.Parse(start.AuthorizationURL)
		if err != nil || issuer != address.Scheme+"://"+address.Host || address.User != nil {
			t.Fatal("sign-in returned a URL on the wrong issuer")
		}
		query := address.Query()
		if query.Get("state") != oidcState(start.ID) || query.Get("redirect_uri") != redirectURI || len(query.Get("nonce")) != 43 {
			t.Fatal("sign-in returned invalid browser parameters")
		}
		return start, query
	}

	builtinStart, builtinQuery := begin(builtinClient, builtinSettings.Issuer, builtinCallback)
	externalStart, externalQuery := begin(externalClient, external.URL, externalCallback)
	if builtinStart.KeyChallenge == nil || externalStart.KeyChallenge != nil {
		t.Fatal("broker selected the wrong sign-in ceremony for an enrollment")
	}
	if status, redirect := browserGet(builtinStart.AuthorizationURL); status != http.StatusForbidden || redirect != nil {
		t.Fatalf("built-in authorization accepted an unproved browser request: %d", status)
	}

	assertion := contract.NetworkKeyAssertion{
		ChallengeID: builtinStart.KeyChallenge.ID,
		Response:    hardware.Assertion(builtinStart.KeyChallenge.Options),
	}
	authorize := ScopedOIDCAuthorization{ID: builtinStart.ID, Assertion: assertion}
	if err := externalClient.Call(ctx, ScopedOIDCAuthorizePath, authorize, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("a separate enrollment could submit the built-in authorization: %v", err)
	}
	if err := builtinClient.Call(ctx, ScopedOIDCAuthorizePath, authorize, nil); err != nil {
		t.Fatalf("built-in hardware proof failed: %v", err)
	}

	status, redirect := browserGet(builtinStart.AuthorizationURL)
	if status != http.StatusFound || redirect == nil || redirect.Scheme+"://"+redirect.Host+redirect.Path != builtinCallback ||
		redirect.Query().Get("state") != builtinQuery.Get("state") || redirect.Query().Get("code") == "" {
		t.Fatalf("built-in issuer failed to authorize a browser redirect: %d", status)
	}
	if status, _ := browserGet(externalCallback + "?" + redirect.RawQuery); status != http.StatusForbidden {
		t.Fatalf("external callback accepted a built-in authorization: %d", status)
	}
	if status, _ := browserGet(redirect.String()); status != http.StatusOK {
		t.Fatalf("built-in OIDC callback failed: %d", status)
	}
	if status, _ := browserGet(builtinStart.AuthorizationURL); status != http.StatusForbidden {
		t.Fatalf("built-in browser link could exchange a second authorization: %d", status)
	}

	externalResponse := url.Values{"state": {externalQuery.Get("state")}, "code": {"external-test-code"}}
	if status, _ := browserGet(builtinCallback + "?" + externalResponse.Encode()); status != http.StatusForbidden {
		t.Fatalf("built-in callback accepted an external authorization: %d", status)
	}
	now := time.Now()
	payload, err := json.Marshal(map[string]any{
		"iss": external.URL, "sub": externalUser.Subject, "aud": oidcTestClientID, "nonce": externalQuery.Get("nonce"),
		"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "role": "owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	idToken, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, externalCallback+"?"+externalResponse.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	callbackStatus := make(chan int, 1)
	go func() {
		response, err := browser.Do(request)
		if err != nil {
			callbackStatus <- 0
			return
		}
		response.Body.Close()
		callbackStatus <- response.StatusCode
	}()
	exchange := awaitOIDCTestExchange(t, exchanges, externalResponse.Get("code"))
	respondOIDCTestExchange(t, exchange, idToken)
	if status := <-callbackStatus; status != http.StatusOK {
		t.Fatalf("external OIDC callback failed: %d", status)
	}

	if err := externalClient.Call(ctx, ScopedOIDCRedeemPath, ScopedOIDCRedemption{ID: builtinStart.ID}, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("external enrollment redeemed the built-in authorization: %v", err)
	}
	if err := builtinClient.Call(ctx, ScopedOIDCRedeemPath, ScopedOIDCRedemption{ID: externalStart.ID}, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("built-in enrollment redeemed the external authorization: %v", err)
	}

	redeem := func(client *Client, start ScopedOIDCStart, user contract.NetworkMembership) *Client {
		t.Helper()

		var result ScopedOIDCResult
		if err := client.Call(ctx, ScopedOIDCRedeemPath, ScopedOIDCRedemption{ID: start.ID}, &result); err != nil {
			t.Fatal(err)
		}
		if result.Pending || result.Session == nil || result.Session.Token == "" || result.Session.User == nil ||
			*result.Session.User != user || !result.Session.ExpiresAt.After(time.Now()) {
			t.Fatal("redemption returned an invalid session for the enrolled user")
		}
		session := &Client{
			Endpoint: client.Endpoint, Token: result.Session.Token, Identity: client.Identity,
			BrokerKey: client.BrokerKey, HTTP: client.HTTP,
		}
		if err := session.Call(ctx, ScopedStatusPath, struct{}{}, nil); err != nil {
			t.Fatalf("redeemed session could not access the broker: %v", err)
		}
		return session
	}
	builtinSession := redeem(builtinClient, builtinStart, builtinUser)
	externalSession := redeem(externalClient, externalStart, externalUser)

	if err := builtinSession.Call(ctx, contract.NetworkUserRemovePath, builtinUser.NetworkUserIdentity, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("built-in admin session changed membership without a new assertion: %v", err)
	}
	if err := builtinSession.Call(ctx, contract.NetworkUserChangeFinishPath, assertion, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("built-in sign-in assertion was accepted for a privileged change: %v", err)
	}
	changeNetworkUser(t, ctx, builtinSession, hardware, contract.NetworkUserRemovePath, builtinUser.NetworkUserIdentity, nil)
	if err := builtinSession.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("revoked built-in user kept an authenticated session")
	}
	if err := builtinClient.Call(ctx, ScopedOIDCBeginPath, struct{}{}, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("revoked built-in user could start a new login: %v", err)
	}
	if err := externalSession.Call(ctx, ScopedStatusPath, struct{}{}, nil); err != nil {
		t.Fatalf("revoking the built-in user affected a same-subject external user: %v", err)
	}
	changeNetworkUser(t, ctx, owner, hardware, contract.NetworkUserRemovePath, externalUser.NetworkUserIdentity, nil)
	if err := externalSession.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("revoked external user kept an authenticated session")
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("revocation checks did not complete within the test deadline: %v", err)
	}
}

func dualOIDCEnrollments(t *testing.T, ctx context.Context, broker *Broker, owner *Client) (*Client, *Client) {
	t.Helper()

	sourceKey := remoteidentityMustNew(t)
	destinationKey := remoteidentityMustNew(t)
	source := contract.ConnectionMember{Node: "workstation", Fingerprint: remoteidentity.Fingerprint(sourceKey.PublicKey)}
	destination := contract.ConnectionMember{Node: "host", Fingerprint: remoteidentity.Fingerprint(destinationKey.PublicKey)}
	broker.mutex.Lock()
	broker.state.Nodes[source.Node] = Enrollment{MachineKey: sourceKey.PublicKey, TokenHash: Hash("source-worker")}
	broker.state.Nodes[destination.Node] = Enrollment{MachineKey: destinationKey.PublicKey, TokenHash: Hash("target-worker")}
	brokerKey := broker.state.Identity.PublicKey
	broker.mutex.Unlock()

	policy := contract.AccessPolicy{Name: "dual-oidc-clients"}
	enrollClient := func() *Client {
		t.Helper()

		key := remoteidentityMustNew(t)
		token, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		client, err := NewWorkerClient(contract.WorkerConfig{
			Endpoint: owner.Endpoint, Token: token, MachineKey: key.PublicKey,
			MachinePrivateKey: key.PrivateKey, BrokerKey: brokerKey,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.HTTP.CloseIdleConnections)
		policy.Rules = append(policy.Rules, contract.AccessRule{
			ClientKey: key.PublicKey, ClientTokenHash: Hash(token), Source: source, Destination: destination,
			Grants: []contract.AccessGrant{{Feature: "monitoring.system"}},
		})
		return client
	}
	builtin := enrollClient()
	external := enrollClient()
	var preview struct {
		Previous *contract.AccessPolicy `json:"previous"`
		Policy   contract.AccessPolicy  `json:"policy"`
		Digest   string                 `json:"digest"`
	}
	if err := owner.Call(ctx, "/v1/access-policy-preview", accessPolicyChange{Policy: policy}, &preview); err != nil {
		t.Fatal(err)
	}
	if err := owner.Call(ctx, "/v1/access-policy-apply", accessPolicyChange{Policy: policy, ExpectedDigest: preview.Digest}, nil); err != nil {
		t.Fatal(err)
	}
	return builtin, external
}
