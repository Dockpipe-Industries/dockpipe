package remote

import (
	"errors"
	"slices"
	"sort"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// These fixed rejection messages can cross the signed operator boundary.
var (
	errGroupUnavailable = errors.New("blue/green target is unavailable")
	errGroupOffline     = errors.New("neither blue/green member is online")
	errGroupAmbiguous   = errors.New("both blue/green members are online; choose --group-member")
	errGroupMember      = errors.New("selected blue/green member is unavailable")
	errGroupChanged     = errors.New("blue/green worker identity, generation or root changed; preview again")
	errGroupPairing     = errors.New("blue/green member no longer matches its paired identity")
)

func (b *Broker) groupView(group contract.ConnectionGroup) contract.ConnectionGroupView {
	view := contract.ConnectionGroupView{ConnectionGroup: group, Online: []contract.FeatureTarget{}}
	for _, member := range group.Members {
		catalog, exists := b.features.catalogs[member.Node]
		if exists && catalog.Target.Fingerprint == member.Fingerprint && b.featureCatalogCurrent(catalog) {
			view.Online = append(view.Online, catalog.Target)
		}
	}
	return view
}

func (b *Broker) saveGroup(raw []byte) (any, error) {
	var group contract.ConnectionGroup
	if err := decodeFeature(raw, &group); err != nil {
		return nil, err
	}
	if err := group.Validate(); err != nil {
		return nil, err
	}
	if _, exists := b.state.Groups[group.Name]; !exists && len(b.state.Groups) >= contract.MaxConnectionGroups {
		return nil, errors.New("broker connection group capacity reached")
	}

	for _, member := range group.Members {
		enrollment, exists := b.state.Nodes[member.Node]
		if !exists || !b.enrollmentActive(enrollment, time.Now()) || enrollment.TokenHash == "" ||
			remoteidentity.Fingerprint(enrollment.MachineKey) != member.Fingerprint {
			return nil, errGroupPairing
		}
	}

	if b.state.Groups == nil {
		b.state.Groups = make(map[string]contract.ConnectionGroup)
	}
	b.state.Groups[group.Name] = group
	return b.groupView(group), b.save()
}

func (b *Broker) listGroups() []contract.ConnectionGroupView {
	return b.listGroupsFor("")
}

func (b *Broker) listGroupsFor(client string) []contract.ConnectionGroupView {
	groups := make([]contract.ConnectionGroupView, 0, len(b.state.Groups))
	for _, group := range b.state.Groups {
		view := b.groupViewFor(group, client)
		if len(view.Members) > 0 {
			groups = append(groups, view)
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups
}

func (b *Broker) groupViewFor(group contract.ConnectionGroup, client string) contract.ConnectionGroupView {
	view := b.groupView(group)
	if client == "" {
		return view
	}
	allowed := func(node, fingerprint string) bool {
		for _, grant := range b.accessGrants(client, node, fingerprint) {
			if grant.Feature == "workflows.run" && len(grant.Bundles) > 0 {
				return true
			}
		}
		return false
	}
	view.Members = slices.DeleteFunc(slices.Clone(view.Members), func(member contract.ConnectionMember) bool {
		return !allowed(member.Node, member.Fingerprint)
	})
	view.Online = slices.DeleteFunc(view.Online, func(member contract.FeatureTarget) bool {
		return !allowed(member.Node, member.Fingerprint) || !b.features.catalogs[member.Node].WorkflowDelivery
	})
	return view
}

func (b *Broker) resolveGroup(request contract.GroupPreview) (contract.FeatureTarget, error) {
	return b.resolveGroupFor(request, "")
}

func (b *Broker) resolveGroupFor(request contract.GroupPreview, client string) (contract.FeatureTarget, error) {
	var empty contract.FeatureTarget
	group, exists := b.state.Groups[request.Group]
	if !exists {
		return empty, errGroupUnavailable
	}
	view := b.groupViewFor(group, client)
	if len(view.Members) == 0 {
		return empty, errGroupUnavailable
	}
	online := view.Online
	if request.WorkflowDelivery {
		online = slices.DeleteFunc(online, func(target contract.FeatureTarget) bool {
			return !b.features.catalogs[target.Node].WorkflowDelivery
		})
	}
	if len(online) == 0 {
		return empty, errGroupOffline
	}
	if len(online) > 1 && request.GroupMember == "" {
		return empty, errGroupAmbiguous
	}

	for _, target := range online {
		if request.GroupMember != "" && request.GroupMember != target.Node {
			continue
		}
		if client != "" && !slices.ContainsFunc(b.accessGrants(client, target.Node, target.Fingerprint), func(grant contract.AccessGrant) bool {
			return grant.Feature == "workflows.run" && len(grant.Bundles) > 0 &&
				(request.Root == "" && len(grant.Roots) == 0 || slices.Contains(grant.Roots, request.Root))
		}) {
			return empty, errAccessDenied
		}
		if request.Target != empty && request.Target != target {
			return empty, errGroupChanged
		}
		if err := b.validateDeliveryTarget(contract.Submission{Node: target.Node, Target: target, Root: request.Root}); err != nil {
			return empty, errGroupChanged
		}
		return target, nil
	}
	return empty, errGroupMember
}

// Only locally defined error text is safe to display from a signed broker
// response. Provider error pages and arbitrary reflected data stay private.
func groupRejection(message string) error {
	for _, reason := range []error{errGroupUnavailable, errGroupOffline, errGroupAmbiguous, errGroupMember, errGroupChanged, errGroupPairing} {
		if message == reason.Error() {
			return reason
		}
	}
	return nil
}
