package remote

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode"
)

const (
	NetworkUsersPath            = "/v1/network-users"
	NetworkUserSetPath          = "/v1/network-user-set"
	NetworkUserRemovePath       = "/v1/network-user-remove"
	NetworkUserBindPath         = "/v1/network-user-bind"
	NetworkUserKeysPath         = "/v1/network-user-keys"
	NetworkUserChangeBeginPath  = "/v1/network-user-change-begin"
	NetworkUserChangeFinishPath = "/v1/network-user-change-finish"
	// The inventory is returned in one response. This cap keeps it comfortably
	// inside the remote response limit even with maximum-length identities.
	MaxNetworkUsers       = 256
	HardwareKeyUserIssuer = "dockpipe:hardware-key"
)

type NetworkUserIdentity struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

func (identity NetworkUserIdentity) Validate() error {
	if len(identity.Subject) == 0 || len(identity.Subject) > 255 ||
		strings.IndexFunc(identity.Subject, func(character rune) bool {
			return character < 33 || character > 126
		}) >= 0 {
		return errors.New("invalid network user subject")
	}

	if identity.Issuer == HardwareKeyUserIssuer {
		return nil
	}
	if len(identity.Issuer) > 512 || strings.IndexFunc(identity.Issuer, unicode.IsSpace) >= 0 {
		return errors.New("invalid network user issuer")
	}

	issuer, err := url.Parse(identity.Issuer)
	if err != nil || issuer.Scheme != "https" || issuer.Hostname() == "" ||
		issuer.User != nil || issuer.ForceQuery || issuer.RawQuery != "" || strings.ContainsRune(identity.Issuer, '#') {
		return errors.New("network user issuer must be an HTTPS identity provider")
	}

	return nil
}

type NetworkUserRole string

const (
	NetworkRoleAdmin  NetworkUserRole = "admin"
	NetworkRoleMember NetworkUserRole = "member"
)

type NetworkMembership struct {
	NetworkUserIdentity
	Role                  NetworkUserRole `json:"role"`
	CredentialFingerprint string          `json:"credential_fingerprint,omitempty"`
}

func (membership NetworkMembership) Validate() error {
	if err := membership.NetworkUserIdentity.Validate(); err != nil {
		return err
	}
	if membership.Role != NetworkRoleAdmin && membership.Role != NetworkRoleMember {
		return errors.New("network user role must be admin or member")
	}

	if membership.CredentialFingerprint != "" && !featureDigest(membership.CredentialFingerprint) {
		return errors.New("invalid network user hardware credential fingerprint")
	}

	return nil
}

type NetworkUserBinding struct {
	NetworkUserIdentity
	ClientKey string `json:"client_key"`
}

func (binding NetworkUserBinding) Validate() error {
	if err := binding.NetworkUserIdentity.Validate(); err != nil {
		return err
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(binding.ClientKey)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != binding.ClientKey {
		return errors.New("invalid scoped client key")
	}
	return nil
}

type NetworkUserChange struct {
	Path    string          `json:"path"`
	Request json.RawMessage `json:"request"`
}

type NetworkKeyChallenge struct {
	ID      string             `json:"id"`
	Options json.RawMessage    `json:"options"`
	User    *NetworkMembership `json:"user,omitempty"`
}

type NetworkKeyAssertion struct {
	ChallengeID string          `json:"challenge_id"`
	Response    json.RawMessage `json:"response"`
}
