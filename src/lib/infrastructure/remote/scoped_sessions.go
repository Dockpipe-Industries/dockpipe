package remote

import (
	"errors"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

const ScopedSignInPath = "/v1/scoped-sign-in"
const ScopedSignInBeginPath = "/v1/scoped-sign-in-begin"
const namedSessionLifetime = 8 * time.Hour

var ErrNamedSignInRequired = errors.New("this client requires named hardware-key sign-in")

const ScopedSignOutPath = "/v1/scoped-sign-out"
const ScopedStatusPath = "/v1/scoped-status"

// ScopedSignOutRequest identifies exactly one session for revocation using its
// signed device enrollment, without retaining the session bearer token.
type ScopedSignOutRequest struct {
	SessionHash string `json:"session_hash"`
}

type ScopedSession struct {
	AlertsEnabled bool                        `json:"alerts_enabled,omitempty"`
	Token         string                      `json:"token"`
	ExpiresAt     time.Time                   `json:"expires_at"`
	User          *contract.NetworkMembership `json:"user,omitempty"`
}

func (session ScopedSession) CurrentAt(now time.Time) bool {
	return session.ExpiresAt.IsZero() || now.Before(session.ExpiresAt)
}

type scopedSessionRecord struct {
	push      PushRegistration
	lastPush  string
	key       string
	tokenHash string
	source    contract.ConnectionMember
	user      contract.NetworkMembership
	expiresAt time.Time
}

func (b *Broker) signInScoped(rule contract.AccessRule, raw []byte) (ScopedSession, error) {
	var user contract.NetworkMembership
	if identity, named := b.state.NetworkUserClients[rule.ClientKey]; named {
		if identity.Issuer != contract.HardwareKeyUserIssuer {
			return ScopedSession{}, ErrOIDCSignInRequired
		}

		var empty struct{}
		if Decode(raw, &empty) == nil {
			return ScopedSession{}, ErrNamedSignInRequired
		}

		challenge, response, err := b.takeNetworkKeyChallenge(raw)
		current, active := b.networkMembershipForClient(rule.ClientKey)
		if err != nil || !active || challenge.oidcState != "" ||
			challenge.enrollment != rule.ClientKey || challenge.membership != current {
			return ScopedSession{}, errAccessDenied
		}

		keys, err := b.state.PairingKeys.FinishAssertionFor(challenge.session, response, current.CredentialFingerprint)
		if err != nil {
			return ScopedSession{}, errAccessDenied
		}

		b.state.PairingKeys = keys
		if err := b.save(); err != nil {
			return ScopedSession{}, err
		}
		user = current
	} else if Decode(raw, &struct{}{}) != nil {
		return ScopedSession{}, errAccessDenied
	}

	return b.issueScopedSession(rule, user)
}

func (b *Broker) issueScopedSession(rule contract.AccessRule, user contract.NetworkMembership) (ScopedSession, error) {
	token, err := Secret()
	if err != nil {
		return ScopedSession{}, err
	}
	for id, record := range b.scopedSessions {
		if !b.scopedSessionCurrent(record) || record.key == rule.ClientKey {
			delete(b.scopedSessions, id)
		}
	}
	if len(b.scopedSessions) >= contract.MaxAccessRules {
		return ScopedSession{}, errors.New("scoped session capacity reached")
	}
	if b.scopedSessions == nil {
		b.scopedSessions = make(map[string]scopedSessionRecord)
	}

	session := ScopedSession{Token: token}
	if user.Issuer != "" {
		session.User = &user
		session.ExpiresAt = time.Now().Add(namedSessionLifetime).UTC()
	}

	record := scopedSessionRecord{
		key: rule.ClientKey, tokenHash: rule.ClientTokenHash, source: rule.Source, user: user, expiresAt: session.ExpiresAt,
	}
	if route, ok := b.lockedAlerts[record.key]; ok {
		delete(b.lockedAlerts, record.key)
		if b.routeCurrent(route) && route.record.user == user && route.record.source == record.source && route.record.tokenHash == record.tokenHash {
			record.push = route.record.push
			record.lastPush = route.record.lastPush
			session.AlertsEnabled = true
		}
	}
	b.scopedSessions[Hash(token)] = record
	b.revokeScopedConnections()
	return session, nil
}

func (b *Broker) beginNamedSignIn(rule contract.AccessRule, raw []byte) (contract.NetworkKeyChallenge, error) {
	user, active := b.networkMembershipForClient(rule.ClientKey)
	if !active || user.Issuer != contract.HardwareKeyUserIssuer || Decode(raw, &struct{}{}) != nil {
		return contract.NetworkKeyChallenge{}, errAccessDenied
	}
	return b.beginNetworkKeyChallenge(networkKeyChallenge{enrollment: rule.ClientKey, membership: user})
}

func (b *Broker) revokeEnrollmentSession(rule contract.AccessRule, raw []byte) (any, error) {
	var request ScopedSignOutRequest
	if Decode(raw, &request) != nil || !validMachineNonce(request.SessionHash) {
		return nil, errAccessDenied
	}

	if route, ok := b.lockedAlerts[rule.ClientKey]; ok && route.revocation == request.SessionHash {
		delete(b.lockedAlerts, rule.ClientKey)
	}
	record, exists := b.scopedSessions[request.SessionHash]
	if !exists {
		return struct{}{}, nil
	}
	if record.key != rule.ClientKey || record.tokenHash != rule.ClientTokenHash || record.source != rule.Source {
		return nil, errAccessDenied
	}

	delete(b.scopedSessions, request.SessionHash)
	b.revokeScopedConnections()
	return struct{}{}, nil
}

func (b *Broker) scopedSessionCurrent(record scopedSessionRecord) bool {
	if b.poisoned {
		return false
	}

	if _, named := b.state.NetworkUserClients[record.key]; named {
		user, active := b.networkMembershipForClient(record.key)
		if !active || user != record.user || !time.Now().Before(record.expiresAt) {
			return false
		}
	}

	if b.state.AccessPolicy == nil || !b.accessEnrollment(record.source) {
		return false
	}
	for _, rule := range b.state.AccessPolicy.Rules {
		if rule.ClientKey == record.key && rule.Source == record.source && rule.ClientTokenHash == record.tokenHash {
			return true
		}
	}
	return false
}

func (b *Broker) checkOperatorAdmission(admission operatorAdmission) error {
	if admission.scopedClient != "" {
		record, ok := b.scopedSessions[admission.session]
		if !ok || record.key != admission.scopedClient || !b.scopedSessionCurrent(record) ||
			!time.Now().Before(admission.deadline) {
			return errAccessDenied
		}
		return nil
	}
	if b.security == nil {
		return errors.New("OS-authenticated remote access is unavailable")
	}
	return b.security.CheckAdmission(admission)
}

func sameOperatorSession(first, second operatorAdmission) bool {
	return first.session == second.session && first.generation == second.generation &&
		first.scopedClient == second.scopedClient
}

// Revocation is committed under the broker mutex. A later regrant cannot
// revive an existing transport that lost its destination permission.
func (b *Broker) revokeScopedConnections() {
	for state, signIn := range b.oidcSignIns {
		if !b.scopedSessionCurrent(signIn.enrollment) {
			b.discardOIDCSignIn(state, signIn)
		}
	}
	for id, record := range b.scopedSessions {
		if !b.scopedSessionCurrent(record) {
			delete(b.scopedSessions, id)
		}
	}
	if b.desktops != nil {
		for _, record := range b.desktops.records {
			if record.admission.scopedClient != "" && !b.desktopAdministratorAllowed(record.admission, record.open.Target) {
				if record.administratorApproval != nil {
					record.administratorApproval.Denied = true
					record.administratorApproval.Consent = nil
				}
				if record.administrator != nil {
					record.administrator.until = time.Time{}
				}
				if record.administratorRelay != nil {
					record.administratorRelay.cancel()
				}
			}
			if record.admission.scopedClient != "" &&
				(b.checkOperatorAdmission(record.admission) != nil || !b.scopedDesktopAllowed(record.admission, record.open.Target, record.open.Mode)) &&
				record.state != "closed" && record.state != "unknown" && record.state != "closing" {
				record.loseAuthority()
			}
		}
	}
	if b.terminals != nil {
		for _, record := range b.terminals.records {
			if record.admission.scopedClient != "" &&
				(b.checkOperatorAdmission(record.admission) != nil || !b.scopedTerminalAllowed(record.admission, record.open)) {
				record.close = true
				record.notify()
			}
		}
	}
	if b.networks != nil {
		for _, stream := range b.networks.streams {
			if stream.admission.scopedClient != "" &&
				(b.checkOperatorAdmission(stream.admission) != nil || !b.scopedNetworkAllowed(stream.admission, stream.request.Target, stream.request.Address)) {
				stream.cancel()
			}
		}
	}
	for id, admission := range b.features.admissions {
		if admission.scopedClient != "" &&
			(b.checkOperatorAdmission(admission) != nil || !b.featureAllowed(admission.scopedClient, b.features.state.Operations[id].Request)) {
			delete(b.features.admissions, id)
		}
	}
}
