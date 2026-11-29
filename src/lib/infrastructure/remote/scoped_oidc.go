package remote

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

const (
	ScopedOIDCBeginPath           = "/v1/scoped-oidc-begin"
	ScopedOIDCAuthorizePath       = "/v1/scoped-oidc-authorize"
	ScopedOIDCCallbackPath        = "/v1/scoped-oidc-callback"
	ScopedBuiltinOIDCCallbackPath = "/v1/scoped-oidc-builtin-callback"
	ScopedOIDCRedeemPath          = "/v1/scoped-oidc-redeem"
)

var ErrOIDCSignInRequired = errors.New("this client requires named OIDC sign-in")

type ScopedOIDCStart struct {
	AuthorizationURL string                        `json:"authorization_url"`
	ID               string                        `json:"id"`
	ExpiresAt        time.Time                     `json:"expires_at"`
	KeyChallenge     *contract.NetworkKeyChallenge `json:"key_challenge,omitempty"`
}

type ScopedOIDCAuthorization struct {
	ID        string                       `json:"id"`
	Assertion contract.NetworkKeyAssertion `json:"assertion"`
}

type ScopedOIDCRedemption struct {
	ID string `json:"id"`
}

func oidcState(id string) string {
	digest := sha256.Sum256([]byte(id))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

type ScopedOIDCResult struct {
	Session *ScopedSession `json:"session,omitempty"`
	Pending bool           `json:"pending,omitempty"`
}

type scopedOIDCTransaction struct {
	signIn           oidcSignIn
	enrollment       scopedSessionRecord
	provider         *NetworkOIDC
	builtin          *BuiltinOIDC
	authorizationURL string
	keyChallengeID   string
	exchanging       bool
	verified         bool
}

// SetNetworkOIDC installs the operator-selected external provider. Replacing it
// invalidates any pending authorizations and sessions from the previous provider.
func (b *Broker) SetNetworkOIDC(provider *NetworkOIDC) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	if b.oidc == provider {
		return nil
	}
	if provider != nil && b.builtinConnector != nil && provider.issuer == b.builtinConnector.issuer {
		return errors.New("built-in and external OIDC issuers must be distinct")
	}

	previous := b.oidc
	b.oidc = provider
	b.invalidateOIDCProvider(previous)
	return nil
}

func (b *Broker) SetBuiltinOIDC(provider *BuiltinOIDC, connector *NetworkOIDC) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	if (provider == nil) != (connector == nil) || (provider != nil && provider.Issuer() != connector.issuer) {
		return errors.New("built-in issuer and connector must match")
	}
	if connector != nil && b.oidc != nil && connector.issuer == b.oidc.issuer {
		return errors.New("built-in and external OIDC issuers must be distinct")
	}
	if b.builtinOIDC.Load() == provider && b.builtinConnector == connector {
		return nil
	}

	previous := b.builtinConnector
	b.builtinOIDC.Store(provider)
	b.builtinConnector = connector
	b.invalidateOIDCProvider(previous)
	return nil
}

func (b *Broker) oidcForIssuer(issuer string) *NetworkOIDC {
	if b.builtinConnector != nil && b.builtinConnector.issuer == issuer {
		return b.builtinConnector
	}
	if b.oidc != nil && b.oidc.issuer == issuer {
		return b.oidc
	}
	return nil
}

func (b *Broker) invalidateOIDCProvider(previous *NetworkOIDC) {
	if previous == nil {
		return
	}

	for state, signIn := range b.oidcSignIns {
		if signIn.provider == previous {
			b.discardOIDCSignIn(state, signIn)
		}
	}
	for id, record := range b.scopedSessions {
		if record.user.Issuer == previous.issuer {
			delete(b.scopedSessions, id)
		}
	}
	b.revokeScopedConnections()
}

func (b *Broker) discardOIDCSignIn(state string, transaction *scopedOIDCTransaction) {
	delete(b.oidcSignIns, state)
	if transaction.builtin != nil {
		delete(b.networkKeyChallenges, transaction.keyChallengeID)
		transaction.builtin.Cancel(state)
	}
}

func (b *Broker) serveBuiltinOIDC(w http.ResponseWriter, r *http.Request) bool {
	provider := b.builtinOIDC.Load()
	if provider == nil || !provider.Handles(r.URL.Path) {
		return false
	}

	b.mutex.Lock()
	available := !b.poisoned && b.builtinOIDC.Load() == provider
	b.mutex.Unlock()
	if !available {
		http.Error(w, "Broker state unavailable.", http.StatusServiceUnavailable)
		return true
	}

	provider.ServeHTTP(w, r)
	return true
}

func (b *Broker) beginScopedOIDC(rule contract.AccessRule, raw []byte) (ScopedOIDCStart, error) {
	user, active := b.networkMembershipForClient(rule.ClientKey)
	provider := b.oidcForIssuer(user.Issuer)
	if !active || provider == nil || Decode(raw, &struct{}{}) != nil {
		return ScopedOIDCStart{}, errAccessDenied
	}

	// One pending login per enrolled device. A new interactive attempt replaces
	// an abandoned browser link and cannot open a second active exchange.
	now := time.Now()
	for state, transaction := range b.oidcSignIns {
		if !now.Before(transaction.signIn.expires) {
			b.discardOIDCSignIn(state, transaction)
		} else if transaction.enrollment.key == rule.ClientKey {
			if transaction.exchanging {
				return ScopedOIDCStart{}, errAccessDenied
			}
			b.discardOIDCSignIn(state, transaction)
		}
	}
	if len(b.oidcSignIns) >= maxOIDCSignIns {
		return ScopedOIDCStart{}, errors.New("OIDC sign-in capacity reached")
	}

	id, err := Secret()
	if err != nil {
		return ScopedOIDCStart{}, err
	}

	// The browser receives the hash. Only the signed enrollment receives the
	// preimage needed to redeem the result.
	state := oidcState(id)
	authorizationURL, signIn, err := provider.newAuthorization(state)
	if err != nil {
		return ScopedOIDCStart{}, err
	}
	if b.oidcSignIns == nil {
		b.oidcSignIns = make(map[string]*scopedOIDCTransaction)
	}
	start := ScopedOIDCStart{ID: id, AuthorizationURL: authorizationURL, ExpiresAt: signIn.expires.UTC()}
	transaction := &scopedOIDCTransaction{
		signIn: signIn, provider: provider,
		enrollment: scopedSessionRecord{
			key: rule.ClientKey, tokenHash: rule.ClientTokenHash, source: rule.Source,
			user: user, expiresAt: signIn.expires,
		},
	}
	if provider == b.builtinConnector {
		challenge, err := b.beginNetworkKeyChallenge(networkKeyChallenge{
			enrollment: rule.ClientKey, membership: user, oidcState: state,
		})
		if err != nil {
			return ScopedOIDCStart{}, err
		}
		transaction.builtin = b.builtinOIDC.Load()
		transaction.keyChallengeID = challenge.ID
		transaction.authorizationURL = authorizationURL
		start.KeyChallenge = &challenge
	}
	b.oidcSignIns[state] = transaction
	return start, nil
}

func (b *Broker) authorizeScopedOIDC(rule contract.AccessRule, raw []byte) (any, error) {
	var request ScopedOIDCAuthorization
	if Decode(raw, &request) != nil || len(request.ID) != 64 {
		return nil, errAccessDenied
	}

	state := oidcState(request.ID)
	transaction := b.oidcSignIns[state]
	if transaction == nil || transaction.builtin == nil || transaction.keyChallengeID == "" ||
		request.Assertion.ChallengeID != transaction.keyChallengeID || !transaction.matches(rule) {
		return nil, errAccessDenied
	}
	if !b.scopedSessionCurrent(transaction.enrollment) {
		b.discardOIDCSignIn(state, transaction)
		return nil, errAccessDenied
	}

	challenge, err := b.consumeNetworkKeyChallenge(request.Assertion.ChallengeID)
	if err != nil || challenge.oidcState != state || challenge.enrollment != rule.ClientKey ||
		challenge.membership != transaction.enrollment.user {
		b.discardOIDCSignIn(state, transaction)
		return nil, errAccessDenied
	}
	keys, err := b.state.PairingKeys.FinishAssertionFor(challenge.session, request.Assertion.Response, challenge.membership.CredentialFingerprint)
	if err != nil {
		b.discardOIDCSignIn(state, transaction)
		return nil, errAccessDenied
	}

	b.state.PairingKeys = keys
	if err := b.save(); err != nil {
		b.discardOIDCSignIn(state, transaction)
		return nil, err
	}
	if err := transaction.builtin.Approve(transaction.authorizationURL, challenge.membership.NetworkUserIdentity); err != nil {
		b.discardOIDCSignIn(state, transaction)
		return nil, err
	}
	transaction.keyChallengeID = ""
	return struct{}{}, nil
}

func (transaction *scopedOIDCTransaction) matches(rule contract.AccessRule) bool {
	return transaction.enrollment.key == rule.ClientKey && transaction.enrollment.tokenHash == rule.ClientTokenHash &&
		transaction.enrollment.source == rule.Source
}

func (b *Broker) redeemScopedOIDC(rule contract.AccessRule, raw []byte) (ScopedOIDCResult, error) {
	var request ScopedOIDCRedemption
	if Decode(raw, &request) != nil || len(request.ID) != 64 {
		return ScopedOIDCResult{}, errAccessDenied
	}

	state := oidcState(request.ID)
	transaction := b.oidcSignIns[state]
	if transaction == nil || !transaction.matches(rule) {
		return ScopedOIDCResult{}, errAccessDenied
	}

	if !b.scopedSessionCurrent(transaction.enrollment) {
		b.discardOIDCSignIn(state, transaction)
		return ScopedOIDCResult{}, errAccessDenied
	}
	if !transaction.verified {
		return ScopedOIDCResult{Pending: true}, nil
	}

	b.discardOIDCSignIn(state, transaction)
	session, err := b.issueScopedSession(rule, transaction.enrollment.user)
	if err != nil {
		return ScopedOIDCResult{}, err
	}
	return ScopedOIDCResult{Session: &session}, nil
}

func (b *Broker) serveOIDCCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}

	// Bound the encoded code (up to three bytes per escaped byte), state and
	// provider error parameters before parsing the query.
	if len(r.URL.RawQuery) > 32<<10 {
		http.Error(w, "Invalid sign-in response.", http.StatusBadRequest)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	code := query.Get("code")
	if err != nil || len(query["state"]) != 1 || len(query.Get("state")) != base64.RawURLEncoding.EncodedLen(sha256.Size) ||
		len(query["code"])+len(query["error"]) != 1 || len(code) > 8192 ||
		(code == "" && query.Get("error") == "") {
		http.Error(w, "Invalid sign-in response.", http.StatusBadRequest)
		return
	}

	if len(query["iss"]) > 1 || !b.completeOIDCCallback(r, query.Get("state"), code, query.Get("iss")) {
		http.Error(w, "Sign-in could not be completed. Return to Dockpipe to try again.", http.StatusForbidden)
		return
	}
	_, _ = io.WriteString(w, "Sign-in verified. Return to Dockpipe to finish.\n")
}

func (b *Broker) completeOIDCCallback(r *http.Request, state, code, issuer string) bool {
	b.mutex.Lock()
	transaction := b.oidcSignIns[state]
	if b.poisoned || transaction == nil || transaction.exchanging || transaction.verified ||
		transaction.keyChallengeID != "" || (transaction.builtin != nil) != (r.URL.Path == ScopedBuiltinOIDCCallbackPath) ||
		(issuer != "" && issuer != transaction.provider.issuer) {
		b.mutex.Unlock()
		return false
	}
	if code == "" || !b.scopedSessionCurrent(transaction.enrollment) {
		b.discardOIDCSignIn(state, transaction)
		b.mutex.Unlock()
		return false
	}
	if b.oidcExchanges >= maxOIDCSignIns {
		b.mutex.Unlock()
		return false
	}
	transaction.exchanging = true
	b.oidcExchanges++
	b.mutex.Unlock()

	identity, err := transaction.provider.verifyCode(r.Context(), transaction.signIn, code)

	b.mutex.Lock()
	defer b.mutex.Unlock()

	b.oidcExchanges--
	if b.oidcSignIns[state] != transaction {
		return false
	}
	transaction.exchanging = false
	if err != nil || b.poisoned || !b.scopedSessionCurrent(transaction.enrollment) ||
		identity != transaction.enrollment.user.NetworkUserIdentity {
		b.discardOIDCSignIn(state, transaction)
		return false
	}

	transaction.verified = true
	return true
}
