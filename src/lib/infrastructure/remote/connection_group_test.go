package remote

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestConnectionGroupAdmissionAndPinnedAssignment(t *testing.T) {
	broker, admin, blueWorker, _, _, _, blue := featureFixture(t)
	ctx := context.Background()
	identity := remoteidentityMustNew(t)
	token, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	greenConfig := contract.WorkerConfig{Node: "green", Endpoint: admin.Endpoint, Token: token,
		MachineKey: identity.PublicKey, MachinePrivateKey: identity.PrivateKey, BrokerKey: broker.state.Identity.PublicKey}
	greenWorker, err := NewWorkerClient(greenConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(greenWorker.HTTP.CloseIdleConnections)
	broker.mutex.Lock()
	broker.state.Nodes["green"] = Enrollment{TokenHash: Hash(token), MachineKey: identity.PublicKey}
	broker.mutex.Unlock()

	green := contract.FeatureCatalog{Schema: contract.FeatureVersion, WorkflowOnly: true, WorkflowDelivery: true,
		Target: contract.FeatureTarget{Node: "green", Fingerprint: remoteidentity.Fingerprint(identity.PublicKey), Generation: Hash("green-generation")}}
	group := contract.ConnectionGroup{Name: "prod", Members: []contract.ConnectionMember{
		{Node: blue.Target.Node, Fingerprint: blue.Target.Fingerprint},
		{Node: green.Target.Node, Fingerprint: green.Target.Fingerprint},
	}}
	if err := blueWorker.Call(ctx, "/v1/group-save", group, nil); err == nil {
		t.Fatal("worker managed operator group membership")
	}
	var saved contract.ConnectionGroupView
	if err := admin.Call(ctx, "/v1/group-save", group, &saved); err != nil || !slices.Equal(saved.Online, []contract.FeatureTarget{blue.Target}) {
		t.Fatalf("save with one online member: %+v %v", saved, err)
	}
	var groups []contract.ConnectionGroupView
	if err := admin.Call(ctx, "/v1/group-list", struct{}{}, &groups); err != nil || len(groups) != 1 || groups[0].Name != group.Name ||
		!slices.Equal(groups[0].Members, group.Members) || !slices.Equal(groups[0].Online, saved.Online) {
		t.Fatalf("list group inventory: %+v %v", groups, err)
	}

	preview := contract.GroupPreview{GroupSelection: contract.GroupSelection{Group: group.Name}}
	var selected contract.FeatureTarget
	if err := admin.Call(ctx, "/v1/group-preview", preview, &selected); err != nil || selected != blue.Target {
		t.Fatalf("only online worker: %+v %v", selected, err)
	}
	preview.WorkflowDelivery = true
	if err := admin.Call(ctx, "/v1/group-preview", preview, nil); !errors.Is(err, errGroupOffline) {
		t.Fatalf("feature-only member was eligible for bundle delivery: %v", err)
	}
	blue.WorkflowDelivery = true
	if err := blueWorker.Call(ctx, "/v1/features-next", blue, nil); err != nil {
		t.Fatal(err)
	}
	if err := admin.Call(ctx, "/v1/group-preview", preview, &selected); err != nil || selected != blue.Target {
		t.Fatalf("delivery-enabled member was not selected: %+v, %v", selected, err)
	}
	bundle := &contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{{Path: "config.yml", Data: []byte("name: test\nsteps: []\n")}}}
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	submit := contract.SubmitRequest{GroupSelection: preview.GroupSelection, Bundle: bundle,
		Submission: contract.Submission{ID: "blue-job", Node: selected.Node, Target: selected, Root: "project", BundleHash: digest}}
	if err := admin.Call(ctx, "/v1/submit", submit, nil); err != nil {
		t.Fatal(err)
	}
	session := strings.Repeat("a", 64)
	var assigned contract.Job
	if err := blueWorker.Call(ctx, "/v1/next", map[string]string{"session": session}, &assigned); err != nil || assigned.Target != blue.Target {
		t.Fatalf("blue assignment: %+v %v", assigned, err)
	}

	greenWithoutDelivery := green
	greenWithoutDelivery.WorkflowDelivery = false
	if err := greenWorker.Call(ctx, "/v1/features-next", greenWithoutDelivery, nil); err != nil {
		t.Fatal(err)
	}
	if err := admin.Call(ctx, "/v1/group-preview", preview, &selected); err != nil || selected != blue.Target {
		t.Fatalf("a feature-only member affected delivery selection: %+v, %v", selected, err)
	}

	if err := greenWorker.Call(ctx, "/v1/features-next", green, nil); err != nil {
		t.Fatal(err)
	}
	if err := admin.Call(ctx, "/v1/group-preview", preview, nil); !errors.Is(err, errGroupAmbiguous) {
		t.Fatal("two online workers must require a choice", err)
	}
	newJob := submit
	newJob.ID = "changed-after-preview"
	if err := admin.Call(ctx, "/v1/submit", newJob, nil); !errors.Is(err, errGroupAmbiguous) {
		t.Fatal("newly online peer after preview must block automatic admission", err)
	}
	if err := admin.Call(ctx, "/v1/submit", submit, nil); err != nil {
		t.Fatal("lost response to original job must remain recoverable", err)
	}
	preview.GroupMember = blue.Target.Node
	if err := admin.Call(ctx, "/v1/group-preview", preview, &selected); err != nil || selected != blue.Target {
		t.Fatalf("explicit choice of blue: %+v %v", selected, err)
	}
	preview.GroupMember = ""
	newJob.GroupMember = green.Target.Node
	if err := admin.Call(ctx, "/v1/submit", newJob, nil); !errors.Is(err, errGroupChanged) {
		t.Fatal("explicit choice cannot replace reviewed target", err)
	}
	newJob.Target, newJob.Node = green.Target, green.Target.Node
	if err := admin.Call(ctx, "/v1/submit", newJob, nil); !errors.Is(err, errGroupChanged) {
		t.Fatal("green inherited blue root grant", err)
	}
	newJob.Root = ""
	if err := admin.Call(ctx, "/v1/submit", newJob, nil); err != nil {
		t.Fatal("current explicit target rejected", err)
	}
	var greenAssignment contract.Job
	if err := greenWorker.Call(ctx, "/v1/next", map[string]string{"session": session}, &greenAssignment); err != nil || greenAssignment.ID != newJob.ID || greenAssignment.Target != green.Target {
		t.Fatalf("green acquired incorrect job: %+v %v", greenAssignment, err)
	}

	if _, err := deliveryProfile(ctx, greenWorker, t.TempDir(), greenAssignment, greenConfig.Delivery); err == nil {
		t.Fatal("group assignment bypassed the worker-local delivery grant")
	}

	expire := func(node string) {
		broker.mutex.Lock()
		defer broker.mutex.Unlock()
		catalog := broker.features.catalogs[node]
		catalog.ReceivedAt = time.Now().Add(-2 * contract.FeatureCatalogFreshness)
		broker.features.catalogs[node] = catalog
	}
	expire(blue.Target.Node)
	if err := admin.Call(ctx, "/v1/group-preview", preview, &selected); err != nil || selected != green.Target {
		t.Fatal("fresh green worker must be selected after blue expires", err)
	}
	var pinned contract.Job
	if err := admin.Call(ctx, "/v1/job", map[string]string{"id": assigned.ID}, &pinned); err != nil || pinned.Target != blue.Target || pinned.Status != "running" || pinned.Session != session {
		t.Fatalf("existing job moved after active member changed: %+v %v", pinned, err)
	}
	preview.GroupMember = blue.Target.Node
	if err := admin.Call(ctx, "/v1/group-preview", preview, nil); !errors.Is(err, errGroupMember) {
		t.Fatal("explicit offline member was redirected", err)
	}
	preview.GroupMember = ""
	expire(green.Target.Node)
	if err := admin.Call(ctx, "/v1/group-preview", preview, nil); !errors.Is(err, errGroupOffline) {
		t.Fatal("expired workers were selected", err)
	}

	restarted, err := NewBroker(filepath.Dir(broker.path))
	if err != nil {
		t.Fatal(err)
	}
	recovered := restarted.listGroups()
	if len(recovered) != 1 || !slices.Equal(recovered[0].Members, group.Members) || len(recovered[0].Online) != 0 {
		t.Fatalf("restart must retain exact enrollments and require new presence: %+v", recovered)
	}
}

func TestConnectionGroupRejectsChangedPairingAndInvalidMembers(t *testing.T) {
	broker, _, _, config, _, _, catalog := featureFixture(t)
	member := contract.ConnectionMember{Node: config.Node, Fingerprint: catalog.Target.Fingerprint}
	other := contract.ConnectionMember{Node: "other", Fingerprint: Hash("different-machine")}
	for _, members := range [][]contract.ConnectionMember{{member}, {member, member}, {member, other, other}, {member, {Node: "other", Fingerprint: member.Fingerprint}}} {
		group := contract.ConnectionGroup{Name: "pair", Members: members}
		if _, err := broker.saveGroup(marshal(t, group)); err == nil {
			t.Fatalf("invalid members accepted: %+v", members)
		}
	}
	group := contract.ConnectionGroup{Name: "pair", Members: []contract.ConnectionMember{member, other}}
	if _, err := broker.saveGroup(marshal(t, group)); !errors.Is(err, errGroupPairing) {
		t.Fatal("unpaired identity accepted", err)
	}
	otherIdentity := remoteidentityMustNew(t)
	group.Members[1].Fingerprint = remoteidentity.Fingerprint(otherIdentity.PublicKey)
	broker.state.Nodes[other.Node] = Enrollment{TokenHash: Hash("other-token"), MachineKey: otherIdentity.PublicKey}
	if _, err := broker.saveGroup(marshal(t, group)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(broker.groupView(group).Online, []contract.FeatureTarget{catalog.Target}) {
		t.Fatal("saved group did not include the published member")
	}
	broker.state.Nodes[member.Node] = Enrollment{TokenHash: Hash("new-token"), MachineKey: remoteidentityMustNew(t).PublicKey}
	if len(broker.groupView(group).Online) != 0 {
		t.Fatal("repaired worker inherited previous membership")
	}
}
