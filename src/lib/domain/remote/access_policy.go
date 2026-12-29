package remote

import (
	"encoding/base64"
	"errors"
	"slices"
)

// AccessPolicy is the broker's complete delegation matrix. The owner
// applies it through the existing OS-authenticated management channel.
type AccessPolicy struct {
	Name       string            `json:"name"`
	Rules      []AccessRule      `json:"rules"`
	Groups     []AccessGroup     `json:"access_groups,omitempty"`
	GroupLinks []AccessGroupLink `json:"access_group_links,omitempty"`
}

type AccessRule struct {
	Source          ConnectionMember     `json:"source" yaml:"source"`
	ClientTokenHash string               `json:"client_token_hash" yaml:"client_token_hash"`
	ClientKey       string               `json:"client_key" yaml:"client_key"`
	User            *NetworkUserIdentity `json:"user,omitempty" yaml:"user,omitempty"`
	Destination     ConnectionMember     `json:"destination" yaml:"destination"`
	Grants          []AccessGrant        `json:"grants" yaml:"grants"`
}

type AccessGrant struct {
	Feature    string   `json:"feature" yaml:"feature"`
	Scope      string   `json:"scope,omitempty" yaml:"scope,omitempty"`
	Roots      []string `json:"roots,omitempty" yaml:"roots,omitempty"`
	Bundles    []string `json:"bundles,omitempty" yaml:"bundles,omitempty"`
	Profiles   []string `json:"profiles,omitempty" yaml:"profiles,omitempty"`
	Addresses  []string `json:"addresses,omitempty" yaml:"addresses,omitempty"`
	Containers []string `json:"containers,omitempty" yaml:"containers,omitempty"`
}

const MaxAccessRules = 128
const MaxAccessGrants = 17

// A compact rule including 32 values per selector, all 17 feature grants,
// and the longer DNS selectors fits within 64 KiB with its identity fields.
// The two-policy preview response fits within MaxBody.
const MaxAccessPolicyBody = (MaxAccessRules + 1) * (64 << 10)
const MaxPairingGrantsBody = (64 + 1) * (64 << 10)

func validClientPublicKey(value string) bool {
	if len(value) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}

	key, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(key) == 32 && base64.RawURLEncoding.EncodeToString(key) == value
}

func (policy AccessPolicy) Validate() error {
	if !ValidID(policy.Name) || len(policy.Rules) > MaxAccessRules {
		return errors.New("invalid access policy name or rule count")
	}
	if err := policy.validateAccessGroups(); err != nil {
		return err
	}
	batchClients := map[string]bool{}
	clientsByKey := map[string]AccessRule{}
	keysByToken := map[string]string{}
	pairs := map[[2]string]bool{}
	for _, rule := range policy.Rules {
		if !validClientPublicKey(rule.ClientKey) ||
			!featureDigest(rule.ClientTokenHash) || !ValidID(rule.Source.Node) || !featureDigest(rule.Source.Fingerprint) ||
			!ValidID(rule.Destination.Node) || !featureDigest(rule.Destination.Fingerprint) ||
			rule.Source == rule.Destination || len(rule.Grants) == 0 || len(rule.Grants) > MaxAccessGrants {
			return errors.New("invalid access policy identities or grant count")
		}
		if rule.User != nil && rule.User.Validate() != nil {
			return errors.New("invalid access policy network user")
		}
		pair := [2]string{rule.ClientKey, rule.Destination.Node}
		previous, known := clientsByKey[rule.ClientKey]
		priorKey, tokenKnown := keysByToken[rule.ClientTokenHash]
		if known && (previous.Source != rule.Source || previous.ClientTokenHash != rule.ClientTokenHash) ||
			tokenKnown && priorKey != rule.ClientKey || pairs[pair] {
			return errors.New("access policy repeats a destination or assigns one client key to multiple sources")
		}
		clientsByKey[rule.ClientKey] = rule
		keysByToken[rule.ClientTokenHash] = rule.ClientKey
		pairs[pair] = true

		features := map[string]bool{}
		for _, grant := range rule.Grants {
			if features[grant.Feature] || !grant.valid() {
				return errors.New("invalid or duplicate access grant")
			}
			features[grant.Feature] = true
		}
		batch := features[BatchFeature]
		if (batch && len(rule.Grants) != 1) || (known && batchClients[rule.ClientKey] != batch) {
			return errors.New("workflow batch clients require a dedicated key with only batch grants")
		}
		batchClients[rule.ClientKey] = batch

		if features["desktop.administrator-input"] && (!features["desktop.view"] || !features["desktop.control"]) {
			return errors.New("desktop administrator input requires desktop.view and desktop.control for the same destination")
		}
	}
	return nil
}

func (grant AccessGrant) valid() bool {
	if grant.Scope != "" {
		switch grant.Feature {
		case "files.read", "files.write", "git.read", "git.write", "git.publish", "browser.connect", "containers.read", "containers.control", "terminal.container", "terminal.restricted", "workflows.run":
		default:
			return false
		}
		switch grant.Scope {
		case "all":
			return len(grant.Roots)+len(grant.Profiles)+len(grant.Bundles)+len(grant.Addresses)+len(grant.Containers) == 0
		case "limit":
		default:
			return false
		}
	}

	if !validAccessValues(grant.Roots, ValidID) || !validAccessValues(grant.Profiles, ValidID) ||
		!validAccessValues(grant.Bundles, featureDigest) || !validAccessValues(grant.Containers, featureDigest) ||
		!validAccessValues(grant.Addresses, validAccessAddress) {
		return false
	}

	if len(grant.Addresses) != 0 && grant.Feature != "browser.connect" ||
		len(grant.Containers) != 0 && grant.Feature != "terminal.container" && grant.Feature != "containers.read" && grant.Feature != "containers.control" {
		return false
	}

	switch grant.Feature {
	case "files.read", "files.write", "git.read", "git.write", "git.publish", "terminal.host", "terminal.restricted":
		return len(grant.Roots) > 0 && len(grant.Bundles)+len(grant.Profiles) == 0
	case "containers.read", "containers.control":
		return grant.Scope == "limit" && len(grant.Containers) > 0 && len(grant.Roots)+len(grant.Bundles)+len(grant.Profiles) == 0
	case "desktop.view", "desktop.control", "desktop.administrator-input", "monitoring.system", "monitoring.containers":
		return len(grant.Roots)+len(grant.Bundles)+len(grant.Profiles) == 0
	case "browser.connect":
		return len(grant.Addresses) > 0 && len(grant.Roots)+len(grant.Bundles)+len(grant.Profiles) == 0
	case "terminal.container":
		return len(grant.Containers) > 0 && len(grant.Roots)+len(grant.Bundles)+len(grant.Profiles) == 0
	case "approvals.host":
		return grant.Scope == "" && len(grant.Profiles) > 0 && len(grant.Roots)+len(grant.Bundles) == 0
	case "approvals.bindings":
		return grant.Scope == "" && len(grant.Bundles) > 0 && len(grant.Roots)+len(grant.Profiles) == 0
	case BatchFeature:
		return grant.Scope == "" && len(grant.Bundles) > 0 && len(grant.Profiles) == 0
	case "workflows.run":
		return len(grant.Bundles)+len(grant.Profiles) > 0
	default:
		return false
	}
}

func (grant AccessGrant) AllowsRoot(root string) bool {
	if root == "" {
		return len(grant.Roots) == 0
	}

	return grant.Scope == "all" || slices.Contains(grant.Roots, root)
}

func (grant AccessGrant) AllowsContainer(container string) bool {
	return featureDigest(container) && (grant.Scope == "all" || slices.Contains(grant.Containers, container))
}

func validAccessValues(values []string, valid func(string) bool) bool {
	if len(values) > 32 {
		return false
	}
	seen := map[string]bool{}
	for _, value := range values {
		if !valid(value) || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func (grant AccessGrant) AllowsWorkflow(submission Submission) bool {
	if grant.Feature != "workflows.run" {
		return false
	}
	if submission.BundleHash == "" {
		return ValidID(submission.Profile) && (grant.Scope == "all" || slices.Contains(grant.Profiles, submission.Profile))
	}
	return slices.Contains(grant.Bundles, submission.BundleHash) &&
		(submission.Root == "" && len(grant.Roots) == 0 || slices.Contains(grant.Roots, submission.Root))
}
