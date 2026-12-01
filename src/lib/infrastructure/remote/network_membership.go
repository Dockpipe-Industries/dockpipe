package remote

import (
	"errors"
	"slices"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/hardwarekey"
)

func validateNetworkMemberships(memberships []contract.NetworkMembership) error {
	if len(memberships) > contract.MaxNetworkUsers {
		return errors.New("network user capacity exceeded")
	}

	seen := make(map[contract.NetworkUserIdentity]struct{}, len(memberships))
	credentials := make(map[string]bool)
	for _, membership := range memberships {
		if err := membership.Validate(); err != nil {
			return err
		}
		if _, exists := seen[membership.NetworkUserIdentity]; exists {
			return errors.New("duplicate network user identity")
		}

		seen[membership.NetworkUserIdentity] = struct{}{}
		if key := membership.CredentialFingerprint; key != "" {
			if credentials[key] {
				return errors.New("one hardware credential cannot identify multiple network users")
			}
			credentials[key] = true
		}
	}

	return nil
}

func (b *Broker) manageNetworkUsers(path string, raw []byte) (any, error) {
	switch path {
	case contract.NetworkUsersPath:
		if err := Decode(raw, &struct{}{}); err != nil {
			return nil, err
		}

		return append([]contract.NetworkMembership{}, b.state.NetworkUsers...), nil
	case contract.NetworkUserSetPath:
		var membership contract.NetworkMembership
		if err := Decode(raw, &membership); err != nil {
			return nil, err
		}
		if err := membership.Validate(); err != nil {
			return nil, err
		}

		if membership.CredentialFingerprint != "" && !b.hasNetworkCredential(membership.CredentialFingerprint) {
			return nil, errors.New("network user hardware credential is not registered")
		}
		if b.builtinConnector != nil && b.builtinConnector.issuer == membership.Issuer && membership.CredentialFingerprint == "" {
			return nil, errors.New("built-in sign-in requires a registered hardware credential")
		}

		memberships := append([]contract.NetworkMembership(nil), b.state.NetworkUsers...)
		if index := b.networkUserIndex(membership.NetworkUserIdentity); index >= 0 {
			if memberships[index] == membership {
				return membership, nil
			}
			memberships[index] = membership
		} else {
			memberships = append(memberships, membership)
		}
		if err := validateNetworkMemberships(memberships); err != nil {
			return nil, err
		}

		b.state.NetworkUsers = memberships
		b.invalidateNetworkKeyChallenges(membership.NetworkUserIdentity, "")
		return membership, nil
	case contract.NetworkUserBindPath:
		var binding contract.NetworkUserBinding
		if err := Decode(raw, &binding); err != nil || binding.Validate() != nil {
			return nil, errAccessDenied
		}
		index := b.networkUserIndex(binding.NetworkUserIdentity)
		if index < 0 || !b.bindableNetworkUser(b.state.NetworkUsers[index]) || !b.networkClientExists(binding.ClientKey) {
			return nil, errAccessDenied
		}
		if _, exists := b.state.NetworkUserClients[binding.ClientKey]; !exists && len(b.state.NetworkUserClients) >= contract.MaxAccessRules {
			return nil, errors.New("named client capacity reached")
		}
		if b.state.NetworkUserClients == nil {
			b.state.NetworkUserClients = make(map[string]contract.NetworkUserIdentity)
		}
		if b.state.NetworkUserClients[binding.ClientKey] != binding.NetworkUserIdentity {
			b.state.NetworkUserClients[binding.ClientKey] = binding.NetworkUserIdentity
			b.invalidateNetworkKeyChallenges(contract.NetworkUserIdentity{}, binding.ClientKey)
		}
		return binding, nil
	case contract.NetworkUserRemovePath:
		var identity contract.NetworkUserIdentity
		if err := Decode(raw, &identity); err != nil {
			return nil, err
		}
		if err := identity.Validate(); err != nil {
			return nil, err
		}

		index := b.networkUserIndex(identity)
		if index < 0 {
			return struct{}{}, nil
		}
		b.state.NetworkUsers = slices.Delete(b.state.NetworkUsers, index, index+1)
		b.invalidateNetworkKeyChallenges(identity, "")

		return struct{}{}, nil
	default:
		return nil, errors.New("invalid network user operation")
	}
}

func (b *Broker) networkUserIndex(identity contract.NetworkUserIdentity) int {
	return slices.IndexFunc(b.state.NetworkUsers, func(membership contract.NetworkMembership) bool {
		return membership.NetworkUserIdentity == identity
	})
}

func (b *Broker) networkClientExists(key string) bool {
	return b.state.AccessPolicy != nil && slices.ContainsFunc(b.state.AccessPolicy.Rules, func(rule contract.AccessRule) bool {
		return rule.ClientKey == key && b.accessEnrollment(rule.Source)
	})
}

func (b *Broker) hasNetworkCredential(fingerprint string) bool {
	return b.state.PairingKeys != nil && slices.ContainsFunc(b.state.PairingKeys.Keys, func(key hardwarekey.RegisteredKey) bool {
		return hardwarekey.CredentialFingerprint(key.Credential.ID) == fingerprint
	})
}

func (b *Broker) networkMembershipForClient(key string) (contract.NetworkMembership, bool) {
	identity, bound := b.state.NetworkUserClients[key]
	if !bound {
		return contract.NetworkMembership{}, false
	}
	index := b.networkUserIndex(identity)
	if index < 0 {
		return contract.NetworkMembership{}, false
	}
	membership := b.state.NetworkUsers[index]
	return membership, b.bindableNetworkUser(membership)
}

func (b *Broker) bindableNetworkUser(membership contract.NetworkMembership) bool {
	provider := b.oidcForIssuer(membership.Issuer)
	if membership.Issuer == contract.HardwareKeyUserIssuer || (provider != nil && provider == b.builtinConnector) {
		return membership.CredentialFingerprint != "" && b.hasNetworkCredential(membership.CredentialFingerprint)
	}
	return provider != nil &&
		(membership.CredentialFingerprint == "" || b.hasNetworkCredential(membership.CredentialFingerprint))
}
