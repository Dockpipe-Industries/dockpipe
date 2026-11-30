package remote

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func pairingClientMessage(request contract.PairingRequest) []byte {
	return append([]byte("dockpipe.pairing-client.v1\n"), pairingIdentityMessage(request)...)
}

// SignPairingClient proves possession of the separate scoped client key.
func SignPairingClient(request *contract.PairingRequest, identity remoteidentity.Identity) error {
	if request.Client == nil || request.Client.Key != identity.PublicKey || !validMachineNonce(request.Nonce) {
		return errors.New("a signed pairing request and matching scoped client key are required")
	}

	proof, err := identity.Sign(pairingClientMessage(*request))
	request.ClientProof = proof
	return err
}

func validPairingClient(request contract.PairingRequest) bool {
	if request.Client == nil {
		return request.ClientProof == ""
	}

	client := request.Client
	digest, err := hex.DecodeString(client.TokenHash)
	return err == nil && len(digest) == 32 && strings.ToLower(client.TokenHash) == client.TokenHash &&
		client.TokenHash != Hash(request.Token) && client.Key != request.MachineKey &&
		remoteidentity.Verify(client.Key, pairingClientMessage(request), request.ClientProof)
}

func samePairingClient(left, right *contract.PairingClient) bool {
	if left == nil || right == nil {
		return left == right
	}

	return *left == *right
}

func (b *Broker) hasPairingGrants(node string, client *contract.PairingClient) bool {
	if b.state.AccessPolicy == nil {
		return false
	}

	for _, rule := range b.state.AccessPolicy.Rules {
		if rule.Source.Node == node && rule.ClientKey == client.Key && rule.ClientTokenHash == client.TokenHash &&
			rule.Source.Fingerprint == remoteidentity.Fingerprint(b.state.Nodes[node].MachineKey) {
			return true
		}
	}

	return false
}

func (b *Broker) pairingPolicyDigest() string {
	data, _ := json.Marshal(b.state.AccessPolicy)
	return Hash(string(data))
}

func (b *Broker) pairingAccessPolicy(pairing PairingSession, grants []contract.PairingGrant) (*contract.AccessPolicy, error) {
	previous := b.state.AccessPolicy
	policy := contract.AccessPolicy{Name: "network"}
	if previous != nil {
		policy = *previous
		policy.Rules = slices.Clone(policy.Rules)
		if !pairing.ExistingEnrollment {
			// Re-enrollment cannot revive rules reviewed for an older enrollment,
			// even when the device presents the same machine key.
			policy.Rules = slices.DeleteFunc(policy.Rules, func(rule contract.AccessRule) bool {
				return rule.Source.Node == pairing.Node || rule.Destination.Node == pairing.Node
			})
		}
	}

	if pairing.Client == nil && len(grants) == 0 {
		if previous == nil || len(policy.Rules) == len(previous.Rules) {
			return previous, nil
		}
		return &policy, nil
	}
	if pairing.Client == nil || len(grants) == 0 || len(grants) > 64 {
		return nil, errors.New("choose access for a verified scoped client")
	}

	client := pairing.Client
	if client.Key == b.state.Identity.PublicKey || client.TokenHash == b.state.AdminHash {
		return nil, errors.New("broker owner credentials cannot be assigned to a scoped client")
	}
	for _, enrolled := range b.state.Nodes {
		if client.Key == enrolled.MachineKey || client.TokenHash == enrolled.TokenHash {
			return nil, errors.New("worker credentials cannot be assigned to a scoped client")
		}
	}

	source := contract.ConnectionMember{Node: pairing.Node, Fingerprint: remoteidentity.Fingerprint(pairing.MachineKey)}
	for _, choice := range grants {
		if !b.accessEnrollment(choice.Destination) {
			return nil, errors.New("a selected machine is no longer paired with the reviewed identity")
		}
		if !policy.AllowsGroupAccess(source, choice.Destination) {
			return nil, errors.New("the network access groups isolate a selected machine from the requesting device")
		}

		policy.Rules = append(policy.Rules, contract.AccessRule{
			Source: source, Destination: choice.Destination,
			ClientKey: client.Key, ClientTokenHash: client.TokenHash,
			Grants: choice.Grants,
		})
	}
	if err := policy.Validate(); err != nil {
		return nil, err
	}

	return &policy, nil
}
