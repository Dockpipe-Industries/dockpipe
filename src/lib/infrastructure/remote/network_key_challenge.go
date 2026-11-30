package remote

import (
	"encoding/json"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/hardwarekey"
	"github.com/go-webauthn/webauthn/webauthn"
)

const maxNetworkKeyChallenges = 32

type networkKeyChallenge struct {
	session    webauthn.SessionData
	actor      operatorAdmission
	enrollment string
	membership contract.NetworkMembership
	change     contract.NetworkUserChange
	oidcState  string
}

func (b *Broker) beginNetworkKeyChallenge(challenge networkKeyChallenge) (contract.NetworkKeyChallenge, error) {
	if b.state.PairingKeys == nil {
		return contract.NetworkKeyChallenge{}, errAccessDenied
	}

	now := time.Now()
	var replaced []string
	var scopedCount int
	for id, existing := range b.networkKeyChallenges {
		if !now.Before(existing.session.Expires) {
			delete(b.networkKeyChallenges, id)
			continue
		}
		if challenge.enrollment != "" && challenge.oidcState == "" &&
			existing.enrollment == challenge.enrollment && existing.oidcState == "" {
			replaced = append(replaced, id)
			continue
		}
		if existing.enrollment != "" || existing.actor.scopedClient != "" {
			scopedCount++
		}
	}

	// Reserve at least one slot for an owner membership change.
	scoped := challenge.enrollment != "" || challenge.actor.scopedClient != ""
	if len(b.networkKeyChallenges)-len(replaced) >= maxNetworkKeyChallenges ||
		(scoped && scopedCount >= maxNetworkKeyChallenges-1) {
		return contract.NetworkKeyChallenge{}, errAccessDenied
	}

	options, session, err := b.state.PairingKeys.BeginAssertionFor(challenge.membership.CredentialFingerprint)
	if err != nil {
		return contract.NetworkKeyChallenge{}, err
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		return contract.NetworkKeyChallenge{}, err
	}
	id, err := Secret()
	if err != nil {
		return contract.NetworkKeyChallenge{}, err
	}

	challenge.session = *session
	if b.networkKeyChallenges == nil {
		b.networkKeyChallenges = make(map[string]networkKeyChallenge)
	}
	for _, oldID := range replaced {
		delete(b.networkKeyChallenges, oldID)
	}
	b.networkKeyChallenges[id] = challenge

	result := contract.NetworkKeyChallenge{ID: id, Options: encoded}
	if challenge.enrollment != "" {
		result.User = &challenge.membership
	}
	return result, nil
}

func (b *Broker) takeNetworkKeyChallenge(raw []byte) (networkKeyChallenge, []byte, error) {
	var request contract.NetworkKeyAssertion
	if Decode(raw, &request) != nil {
		return networkKeyChallenge{}, nil, errAccessDenied
	}

	challenge, err := b.consumeNetworkKeyChallenge(request.ChallengeID)
	if err != nil {
		return networkKeyChallenge{}, nil, err
	}
	return challenge, request.Response, nil
}

func (b *Broker) consumeNetworkKeyChallenge(id string) (networkKeyChallenge, error) {
	challenge, ok := b.networkKeyChallenges[id]
	delete(b.networkKeyChallenges, id)
	if !ok || b.state.PairingKeys == nil || !time.Now().Before(challenge.session.Expires) {
		return networkKeyChallenge{}, errAccessDenied
	}
	return challenge, nil
}

func (b *Broker) networkUserOperator(path string, raw []byte, admission operatorAdmission) (any, error) {
	var membership contract.NetworkMembership
	if admission.scopedClient != "" {
		record, ok := b.scopedSessions[admission.session]
		if !ok || record.user.Role != contract.NetworkRoleAdmin || !b.scopedSessionCurrent(record) {
			return nil, errAccessDenied
		}
		membership = record.user
	}

	switch path {
	case contract.NetworkUsersPath:
		return b.manageNetworkUsers(path, raw)
	case contract.NetworkUserKeysPath:
		if admission.scopedClient != "" || Decode(raw, &struct{}{}) != nil {
			return nil, errAccessDenied
		}
		keys := []string{}
		if b.state.PairingKeys != nil {
			for _, key := range b.state.PairingKeys.Keys {
				keys = append(keys, hardwarekey.CredentialFingerprint(key.Credential.ID))
			}
		}
		return keys, nil
	case contract.NetworkUserChangeBeginPath:
		if admission.scopedClient != "" && membership.CredentialFingerprint == "" {
			return nil, errAccessDenied
		}

		var change contract.NetworkUserChange
		if Decode(raw, &change) != nil || !allowedNetworkChange(change.Path, admission.scopedClient != "") {
			return nil, errAccessDenied
		}
		return b.beginNetworkKeyChallenge(networkKeyChallenge{actor: admission, membership: membership, change: change})
	case contract.NetworkUserChangeFinishPath:
		challenge, response, err := b.takeNetworkKeyChallenge(raw)
		if err != nil || challenge.enrollment != "" || !sameOperatorSession(challenge.actor, admission) ||
			challenge.membership != membership || !allowedNetworkChange(challenge.change.Path, admission.scopedClient != "") {
			return nil, errAccessDenied
		}
		keys, err := b.state.PairingKeys.FinishAssertionFor(challenge.session, response, membership.CredentialFingerprint)
		if err != nil {
			return nil, errAccessDenied
		}

		result, err := b.manageNetworkUsers(challenge.change.Path, challenge.change.Request)
		if err != nil {
			return nil, err
		}
		b.state.PairingKeys = keys
		if err := b.save(); err != nil {
			b.revokeScopedConnections()
			return nil, err
		}
		clear(b.networkKeyChallenges)
		b.revokeScopedConnections()
		return result, nil
	default:
		return nil, errAccessDenied
	}
}

func allowedNetworkChange(path string, delegated bool) bool {
	return path == contract.NetworkUserRemovePath ||
		(!delegated && (path == contract.NetworkUserSetPath || path == contract.NetworkUserBindPath))
}
