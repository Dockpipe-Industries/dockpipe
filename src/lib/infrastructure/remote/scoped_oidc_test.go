package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestScopedOIDCBrowserCallbackAndSignedRedemption(t *testing.T) {
	_, broker, owner, _ := testBroker(t)
	hardware := loadPairingHardware(t, broker)
	provider, signer, exchanges, replies := newOIDCTestProvider(t)
	browser := httptest.NewTLSServer(broker)
	t.Cleanup(browser.Close)
	redirectURI := browser.URL + ScopedOIDCCallbackPath
	ctx := context.Background()

	connector, err := NewNetworkOIDC(ctx, NetworkOIDCConfig{
		Issuer: provider.URL, ClientID: oidcTestClientID, RedirectURI: redirectURI,
	}, provider.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.SetNetworkOIDC(connector); err != nil {
		t.Fatal(err)
	}

	sourceKey := remoteidentityMustNew(t)
	source := contract.ConnectionMember{Node: "workstation", Fingerprint: remoteidentity.Fingerprint(sourceKey.PublicKey)}
	destinationKey := remoteidentityMustNew(t)
	destination := contract.ConnectionMember{Node: "host", Fingerprint: remoteidentity.Fingerprint(destinationKey.PublicKey)}
	broker.mutex.Lock()
	broker.state.Nodes[destination.Node] = Enrollment{MachineKey: destinationKey.PublicKey, TokenHash: Hash("target-worker")}
	broker.state.Nodes[source.Node] = Enrollment{MachineKey: sourceKey.PublicKey, TokenHash: Hash("test-worker")}
	broker.mutex.Unlock()

	var policy contract.AccessPolicy
	policy.Name = "oidc-clients"
	enrollClient := func() *Client {
		t.Helper()
		key := remoteidentityMustNew(t)
		token, err := Secret()
		if err != nil {
			t.Fatal(err)
		}
		client, err := NewWorkerClient(contract.WorkerConfig{
			Endpoint: owner.Endpoint, Token: token, MachineKey: key.PublicKey,
			MachinePrivateKey: key.PrivateKey, BrokerKey: broker.state.Identity.PublicKey,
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
	client := enrollClient()
	second := enrollClient()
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

	user := contract.NetworkMembership{
		NetworkUserIdentity: contract.NetworkUserIdentity{Issuer: provider.URL, Subject: "expected-subject"},
		Role:                contract.NetworkRoleAdmin,
	}
	changeNetworkUser(t, owner, hardware, contract.NetworkUserSetPath, user, nil)
	for _, enrolled := range []*Client{client, second} {
		changeNetworkUser(t, owner, hardware, contract.NetworkUserBindPath, contract.NetworkUserBinding{
			NetworkUserIdentity: user.NetworkUserIdentity, ClientKey: enrolled.Identity.PublicKey,
		}, nil)
	}
	if err := client.Call(ctx, ScopedSignInPath, struct{}{}, nil); !errors.Is(err, ErrOIDCSignInRequired) {
		t.Fatalf("named enrollment did not require OIDC: %v", err)
	}
	if err := client.Call(ctx, ScopedSignInBeginPath, struct{}{}, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("external account began native sign-in: %v", err)
	}

	begin := func() (ScopedOIDCStart, url.Values) {
		t.Helper()
		var start ScopedOIDCStart
		if err := client.Call(ctx, ScopedOIDCBeginPath, struct{}{}, &start); err != nil {
			t.Fatal(err)
		}
		address, err := url.Parse(start.AuthorizationURL)
		if err != nil {
			t.Fatal(err)
		}
		query := address.Query()
		if query.Get("state") != oidcState(start.ID) || len(query.Get("state")) != 43 || query.Get("redirect_uri") != redirectURI ||
			strings.Contains(start.AuthorizationURL, start.ID) || !start.ExpiresAt.After(time.Now()) {
			t.Fatal("invalid browser link or redemption handle")
		}
		return start, query
	}
	prepareToken := func(query url.Values, subject string) {
		t.Helper()
		claims, err := json.Marshal(map[string]any{
			"iss": provider.URL, "sub": subject, "aud": oidcTestClientID, "nonce": query.Get("nonce"),
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(), "role": "owner",
		})
		if err != nil {
			t.Fatal(err)
		}
		signed, err := signer.Sign(claims)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := signed.CompactSerialize()
		if err != nil {
			t.Fatal(err)
		}
		replies <- raw
	}
	callback := func(query url.Values, suffix string, status int) {
		t.Helper()
		resp, err := browser.Client().Get(redirectURI + "?state=" + query.Get("state") + suffix)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || resp.Header.Get("Cache-Control") != "no-store" ||
			resp.Header.Get("Referrer-Policy") != "no-referrer" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") ||
			resp.Header.Get("Set-Cookie") != "" || strings.Contains(string(body), "token") {
			t.Fatalf("unexpected browser response: %d, %q, %v", resp.StatusCode, body, err)
		}
	}
	redeem := func(enrolled *Client, id string) (ScopedOIDCResult, error) {
		var result ScopedOIDCResult
		err := enrolled.Call(ctx, ScopedOIDCRedeemPath, ScopedOIDCRedemption{ID: id}, &result)
		return result, err
	}

	start, query := begin()
	if result, err := redeem(client, start.ID); err != nil || !result.Pending || result.Session != nil {
		t.Fatalf("unexpected pending redemption: %+v, %v", result, err)
	}
	callback(query, "&code=a&code=b", http.StatusBadRequest)
	prepareToken(query, user.Subject)
	callback(query, "&code=accepted", http.StatusOK)
	<-exchanges
	callback(query, "&code=accepted", http.StatusForbidden)
	if _, err := redeem(second, start.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("different signed enrollment redeemed browser result: %v", err)
	}
	result, err := redeem(client, start.ID)
	if err != nil || result.Pending || result.Session == nil || result.Session.User == nil ||
		*result.Session.User != user || !result.Session.ExpiresAt.After(time.Now()) {
		t.Fatalf("invalid session attributes: %+v, %v", result, err)
	}
	if _, err := redeem(client, start.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("redeemed an already consumed result: %v", err)
	}
	session, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: client.Endpoint, Token: result.Session.Token, MachineKey: client.Identity.PublicKey,
		MachinePrivateKey: client.Identity.PrivateKey, BrokerKey: client.BrokerKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.HTTP.CloseIdleConnections)
	if err := session.Call(ctx, ScopedStatusPath, struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	var nodes []contract.NodeStatus
	if err := session.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil || len(nodes) != 1 || nodes[0].Node != destination.Node {
		t.Fatalf("OIDC session did not receive just the assigned destination: %+v, %v", nodes, err)
	}
	if err := session.Call(ctx, "/v1/access-policy-apply", accessPolicyChange{}, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("OIDC administrator obtained owner policy authority: %v", err)
	}

	change := contract.NetworkUserChange{Path: contract.NetworkUserRemovePath, Request: json.RawMessage(`{}`)}
	if err := session.Call(ctx, contract.NetworkUserChangeBeginPath, change, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("admin without assigned key obtained a privileged ceremony: %v", err)
	}

	start, query = begin()
	prepareToken(query, "different-subject")
	callback(query, "&code=mismatch", http.StatusForbidden)
	select {
	case <-exchanges:
	default:
		t.Fatal("provider did not receive the subject check exchange")
	}
	if _, err := redeem(client, start.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("different subject redeemed enrollment: %v", err)
	}

	start, query = begin()
	callback(query, "&error=access_denied", http.StatusForbidden)
	if _, err := redeem(client, start.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("denied login remained available: %v", err)
	}

	start, query = begin()
	broker.mutex.Lock()
	broker.oidcSignIns[query.Get("state")].enrollment.expiresAt = time.Now().Add(-time.Second)
	broker.mutex.Unlock()
	callback(query, "&code=expired", http.StatusForbidden)
	if _, err := redeem(client, start.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("expired login remained available: %v", err)
	}

	start, query = begin()
	prepareToken(query, user.Subject)
	callback(query, "&code=before-revocation", http.StatusOK)
	<-exchanges
	changeNetworkUser(t, owner, hardware, contract.NetworkUserRemovePath, user.NetworkUserIdentity, nil)
	changeNetworkUser(t, owner, hardware, contract.NetworkUserSetPath, user, nil)
	if _, err := redeem(client, start.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("regrant revived a browser authorization: %v", err)
	}
	if err := session.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("regrant revived a scoped session")
	}

	// Hold the external token exchange open while the owner removes and
	// restores the same membership. Neither the broker nor the old browser
	// transaction may retain authority through this transition.
	start, query = begin()
	returned := make(chan int, 1)
	go func() {
		resp, err := browser.Client().Get(redirectURI + "?state=" + query.Get("state") + "&code=while-revoked")
		if err != nil {
			returned <- 0
			return
		}
		resp.Body.Close()
		returned <- resp.StatusCode
	}()
	select {
	case <-exchanges:
	case <-time.After(2 * time.Second):
		t.Fatal("callback did not reach provider")
	}
	healthCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := owner.Call(healthCtx, "/v1/health", struct{}{}, nil); err != nil {
		t.Fatalf("provider exchange blocked unrelated broker traffic: %v", err)
	}
	changeNetworkUser(t, owner, hardware, contract.NetworkUserRemovePath, user.NetworkUserIdentity, nil)
	changeNetworkUser(t, owner, hardware, contract.NetworkUserSetPath, user, nil)
	prepareToken(query, user.Subject)
	if status := <-returned; status != http.StatusForbidden {
		t.Fatalf("concurrent regrant revived in-flight verification: %d", status)
	}
	if _, err := redeem(client, start.ID); !errors.Is(err, errAccessDenied) {
		t.Fatalf("revoked in-flight exchange issued a session: %v", err)
	}

	// An external admin can make a delegated change only by presenting their
	// explicitly assigned registered credential to a fresh change challenge.
	var fingerprints []string
	if err := owner.Call(ctx, contract.NetworkUserKeysPath, struct{}{}, &fingerprints); err != nil || len(fingerprints) != 1 {
		t.Fatalf("test key discovery: %v", err)
	}
	user.CredentialFingerprint = fingerprints[0]
	changeNetworkUser(t, owner, hardware, contract.NetworkUserSetPath, user, nil)
	start, query = begin()
	prepareToken(query, user.Subject)
	callback(query, "&code=assigned-key", http.StatusOK)
	<-exchanges
	result, err = redeem(client, start.ID)
	if err != nil || result.Session == nil || result.Session.User == nil || *result.Session.User != user {
		t.Fatalf("linked account sign-in failed: %+v, %v", result, err)
	}
	session.Token = result.Session.Token
	if err := session.Call(ctx, contract.NetworkUserRemovePath, user.NetworkUserIdentity, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("OIDC session alone changed membership: %v", err)
	}
	changeNetworkUser(t, session, hardware, contract.NetworkUserRemovePath, user.NetworkUserIdentity, nil)
	if err := session.Call(ctx, ScopedStatusPath, struct{}{}, nil); err == nil {
		t.Fatal("hardware-approved revocation retained the OIDC session")
	}
}
