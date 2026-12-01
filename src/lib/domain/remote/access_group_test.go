package remote

import (
	"strings"
	"testing"
)

func TestAccessGroupBinding(t *testing.T) {
	first := ConnectionMember{Node: "first", Fingerprint: strings.Repeat("a", 64)}
	second := ConnectionMember{Node: "second", Fingerprint: strings.Repeat("b", 64)}
	outside := ConnectionMember{Node: "outside", Fingerprint: strings.Repeat("c", 64)}
	policy := AccessPolicy{Name: "test", Groups: []AccessGroup{{Name: "inside", Members: []ConnectionMember{first, second}}}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	if !policy.AllowsGroupAccess(first, second) || policy.AllowsGroupAccess(first, outside) {
		t.Fatal("group boundary did not admit only same-group traffic")
	}

	policy.GroupLinks = []AccessGroupLink{{From: UngroupedAccess, To: "inside"}}
	if !policy.AllowsGroupAccess(outside, first) || policy.AllowsGroupAccess(first, outside) {
		t.Fatal("group link did not preserve its direction")
	}
	alias := ConnectionMember{Node: "alias", Fingerprint: first.Fingerprint}
	replacement := ConnectionMember{Node: first.Node, Fingerprint: strings.Repeat("d", 64)}
	if policy.AllowsGroupAccess(alias, second) || policy.AllowsGroupAccess(replacement, second) {
		t.Fatal("changed identity escaped its existing group binding")
	}

	policy.Groups = append(policy.Groups, AccessGroup{Name: "other", Members: []ConnectionMember{first}})
	if policy.Validate() == nil {
		t.Fatal("the same machine was assigned to multiple groups")
	}
}
