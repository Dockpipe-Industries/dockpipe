package remote

import (
	"errors"
	"slices"
)

const UngroupedAccess = "ungrouped"

type AccessGroup struct {
	Name    string             `json:"name" yaml:"name"`
	Members []ConnectionMember `json:"members" yaml:"members"`
}

type AccessGroupLink struct {
	From string `json:"from" yaml:"from"`
	To   string `json:"to" yaml:"to"`
}

func (policy AccessPolicy) validateAccessGroups() error {
	const maxGroupMembers = 64
	if len(policy.Groups) > maxGroupMembers || len(policy.GroupLinks) > MaxAccessRules {
		return errors.New("access group limits exceeded")
	}

	names := map[string]bool{UngroupedAccess: true}
	members := make(map[string]bool)
	fingerprints := make(map[string]bool)
	for _, group := range policy.Groups {
		if !ValidID(group.Name) || names[group.Name] || len(group.Members) == 0 ||
			len(members)+len(group.Members) > maxGroupMembers {
			return errors.New("invalid or duplicate access group")
		}
		names[group.Name] = true
		for _, member := range group.Members {
			if !ValidID(member.Node) || !featureDigest(member.Fingerprint) ||
				members[member.Node] || fingerprints[member.Fingerprint] {
				return errors.New("each access group member requires a distinct paired identity")
			}
			members[member.Node] = true
			fingerprints[member.Fingerprint] = true
		}
	}

	links := make(map[AccessGroupLink]bool)
	for _, link := range policy.GroupLinks {
		if link.From == link.To || !names[link.From] || !names[link.To] || links[link] {
			return errors.New("invalid or duplicate directional access group link")
		}
		links[link] = true
	}
	return nil
}

// AccessGroupFor returns false when the node name is reserved by a different
// enrollment. A replacement cannot inherit or escape a stale group boundary.
func (policy AccessPolicy) AccessGroupFor(member ConnectionMember) (string, bool) {
	for _, group := range policy.Groups {
		for _, grouped := range group.Members {
			if grouped.Node == member.Node || grouped.Fingerprint == member.Fingerprint {
				return group.Name, grouped == member
			}
		}
	}
	return UngroupedAccess, true
}

func (policy AccessPolicy) AllowsGroupAccess(source, destination ConnectionMember) bool {
	from, sourceCurrent := policy.AccessGroupFor(source)
	to, destinationCurrent := policy.AccessGroupFor(destination)
	return sourceCurrent && destinationCurrent &&
		(from == to || slices.Contains(policy.GroupLinks, AccessGroupLink{From: from, To: to}))
}
