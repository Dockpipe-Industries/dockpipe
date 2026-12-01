package remote

import "errors"

// Connection groups use the same inventory capacity as the broker's 64 workers.
const MaxConnectionGroups = 64

type ConnectionMember struct {
	Node        string `json:"node" yaml:"node"`
	Fingerprint string `json:"fingerprint" yaml:"fingerprint"`
}

type ConnectionGroup struct {
	Name    string             `json:"name"`
	Members []ConnectionMember `json:"members"`
}

func (group ConnectionGroup) Validate() error {
	if !ValidID(group.Name) || len(group.Members) != 2 {
		return errors.New("a blue/green target requires a name and two paired workers")
	}
	for _, member := range group.Members {
		if !ValidID(member.Node) || !featureDigest(member.Fingerprint) {
			return errors.New("each blue/green member requires its exact paired identity")
		}
	}

	if group.Members[0].Node == group.Members[1].Node || group.Members[0].Fingerprint == group.Members[1].Fingerprint {
		return errors.New("blue/green members require distinct worker names and identities")
	}
	return nil
}

type ConnectionGroupView struct {
	ConnectionGroup
	Online []FeatureTarget `json:"online"`
}

// GroupSelection is an operator admission condition. Workers receive only the
// resolved submission, so neither queued nor running work can resolve it again.
type GroupSelection struct {
	Group       string `json:"group,omitempty"`
	GroupMember string `json:"group_member,omitempty"`
}

func (selection GroupSelection) ValidateSelection() error {
	if selection == (GroupSelection{}) {
		return nil
	}
	if !ValidID(selection.Group) || (selection.GroupMember != "" && !ValidID(selection.GroupMember)) {
		return errors.New("group selection requires a bounded group name and optional member name")
	}
	return nil
}

type GroupPreview struct {
	GroupSelection
	WorkflowDelivery bool          `json:"workflow_delivery,omitempty"`
	Target           FeatureTarget `json:"target,omitzero"`
	Root             string        `json:"root,omitempty"`
}
