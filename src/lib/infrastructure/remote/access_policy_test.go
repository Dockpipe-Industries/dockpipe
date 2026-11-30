package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/model/managedenvironment"
	"gopkg.in/yaml.v3"
)

func TestAccessPolicyIsDirectionalAndRefusesBeforeQueue(t *testing.T) {
	broker, owner, destination, config, _, _, catalog := featureFixture(t)
	ctx := context.Background()

	sourceKey := remoteidentityMustNew(t)
	sourceToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	source := contract.ConnectionMember{Node: "source", Fingerprint: remoteidentity.Fingerprint(sourceKey.PublicKey)}
	broker.mutex.Lock()
	broker.state.Nodes[source.Node] = Enrollment{TokenHash: Hash(sourceToken), MachineKey: sourceKey.PublicKey}
	broker.mutex.Unlock()

	sourceWorker, err := NewWorkerClient(contract.WorkerConfig{
		Node: source.Node, Endpoint: owner.Endpoint, Token: sourceToken,
		MachineKey: sourceKey.PublicKey, MachinePrivateKey: sourceKey.PrivateKey, BrokerKey: config.BrokerKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sourceWorker.HTTP.CloseIdleConnections)
	clientKey := remoteidentityMustNew(t)
	clientToken, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewWorkerClient(contract.WorkerConfig{
		Endpoint: owner.Endpoint, Token: clientToken, MachineKey: clientKey.PublicKey,
		MachinePrivateKey: clientKey.PrivateKey, BrokerKey: config.BrokerKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.HTTP.CloseIdleConnections)

	bundle := &contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{{
		Path: "config.yml", Data: []byte("name: verified\nsteps: []\n"),
	}}}
	bundleDigest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	// The sibling is available on the worker. Only the broker's YAML policy
	// should prevent the scoped client from discovering or using that root.
	catalog.Roots = append(catalog.Roots, contract.FeatureRoot{ID: "sibling", Name: "Sibling", FilesRead: true})
	if err := destination.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}

	configuration := fmt.Sprintf(`schema: dockpipe.environment/v1
name: fleet
kind: access-policy
access:
  - source: {node: %q, fingerprint: %q}
    client_key: %q
    client_token_hash: %q
    destination: {node: %q, fingerprint: %q}
    grants:
      - feature: files.read
        roots: [project]
      - feature: desktop.view
      - feature: terminal.container
        containers: [%q]
      - feature: browser.connect
        addresses: ["example.test:443"]
      - feature: monitoring.system
      - feature: workflows.run
        profiles: [lint]
        bundles: [%q]
        roots: [project]
`, source.Node, source.Fingerprint, clientKey.PublicKey, Hash(clientToken),
		catalog.Target.Node, catalog.Target.Fingerprint, Hash("approved-container"), bundleDigest)
	decoder := yaml.NewDecoder(strings.NewReader(configuration))
	decoder.KnownFields(true)
	var definition managedenvironment.Definition
	if err := decoder.Decode(&definition); err != nil {
		t.Fatal(err)
	}
	if err := definition.Validate(); err != nil {
		t.Fatal(err)
	}
	policy := definition.BrokerAccessPolicy()
	preview := func(policy contract.AccessPolicy) string {
		t.Helper()
		var result struct {
			Digest   string                 `json:"digest"`
			Policy   contract.AccessPolicy  `json:"policy"`
			Previous *contract.AccessPolicy `json:"previous"`
		}
		if err := owner.Call(ctx, "/v1/access-policy-preview", accessPolicyChange{Policy: policy}, &result); err != nil {
			t.Fatal(err)
		}
		return result.Digest
	}
	applyWithDigest := func(policy contract.AccessPolicy, digest string) error {
		return owner.Call(ctx, "/v1/access-policy-apply", accessPolicyChange{Policy: policy, ExpectedDigest: digest}, nil)
	}
	apply := func(policy contract.AccessPolicy) {
		t.Helper()
		if err := applyWithDigest(policy, preview(policy)); err != nil {
			t.Fatal(err)
		}
	}
	apply(policy)
	if err := client.Call(ctx, "/v1/nodes", struct{}{}, nil); err == nil {
		t.Fatal("scoped credential could operate without a signed-in session")
	}
	var session ScopedSession
	if err := client.Call(ctx, ScopedSignInPath, struct{}{}, &session); err != nil {
		t.Fatal(err)
	}
	client.Token = session.Token
	exerciseScopedProtocols(t, broker, owner, client, destination, catalog)

	isolated := policy
	isolated.Groups = []contract.AccessGroup{
		{Name: "engineering", Members: []contract.ConnectionMember{source}},
		{Name: "production", Members: []contract.ConnectionMember{policy.Rules[0].Destination}},
	}
	stale := preview(isolated)
	intermediate := policy
	intermediate.Name = "intermediate"
	var rejection *HTTPError
	if err := applyWithDigest(intermediate, stale); !errors.As(err, &rejection) || rejection.StatusCode != http.StatusConflict {
		t.Fatalf("expected a conflict for a different replacement policy: %v", err)
	}
	apply(intermediate)
	if err := applyWithDigest(isolated, stale); !errors.As(err, &rejection) || rejection.StatusCode != http.StatusConflict {
		t.Fatalf("expected a conflict after the installed policy changed: %v", err)
	}
	apply(isolated)

	broker.mutex.Lock()
	for _, record := range broker.desktopState().records {
		if broker.desktopLease(record) != 0 {
			broker.mutex.Unlock()
			t.Fatal("isolation left an active cross-group desktop lease")
		}
	}
	for _, record := range broker.terminalState().records {
		if broker.terminalLease(record) != 0 {
			broker.mutex.Unlock()
			t.Fatal("isolation left an active cross-group terminal lease")
		}
	}
	broker.mutex.Unlock()
	var nodes []contract.NodeStatus
	if err := client.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil || len(nodes) != 0 {
		t.Fatalf("isolated group appeared in scoped inventory: %+v, %v", nodes, err)
	}
	if err := client.Call(ctx, "/v1/features-read-submit", fileFeatureRequest(t, catalog, "read"), nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("a feature grant crossed the group boundary: %v", err)
	}
	if err := client.Call(ctx, "/v1/submit", contract.Submission{ID: "isolated", Node: catalog.Target.Node, Profile: "lint"}, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("workflow crossed the group boundary: %v", err)
	}
	isolated.GroupLinks = []contract.AccessGroupLink{{From: "production", To: "engineering"}}
	apply(isolated)
	if err := client.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil || len(nodes) != 0 {
		t.Fatalf("reverse group link granted forward visibility: %+v, %v", nodes, err)
	}
	isolated.GroupLinks = []contract.AccessGroupLink{{From: "engineering", To: "production"}}
	apply(isolated)
	if err := client.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil || len(nodes) != 1 ||
		nodes[0].Node != catalog.Target.Node || nodes[0].AccessGroup != "production" {
		t.Fatalf("approved group link did not expose the destination: %+v, %v", nodes, err)
	}
	policy = isolated

	partial := policy
	partial.Rules = slices.Clone(policy.Rules)
	partial.Rules[0].Grants = slices.DeleteFunc(slices.Clone(policy.Rules[0].Grants), func(grant contract.AccessGrant) bool {
		return grant.Feature == "browser.connect"
	})
	var ticket contract.NetworkTicket
	web := contract.NetworkConnect{Schema: contract.NetworkVersion, Target: catalog.Target, Address: "example.test:443"}
	if err := client.Call(ctx, "/v1/network-connect", web, &ticket); err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	stream := broker.networkState().streams[ticket.ID]
	broker.mutex.Unlock()
	checkLease := func(want bool) {
		t.Helper()
		broker.mutex.Lock()
		defer broker.mutex.Unlock()
		if stream == nil || broker.networkValid(stream) != want {
			t.Fatalf("browser lease %s: expected valid=%t", ticket.ID, want)
		}
	}
	checkLease(true)
	apply(partial)
	checkLease(false)
	apply(policy)
	checkLease(false)
	if err := client.Call(ctx, ScopedStatusPath, struct{}{}, nil); err != nil {
		t.Fatalf("one grant change signed out the entire client: %v", err)
	}
	if err := client.Call(ctx, "/v1/access-policy-status", struct{}{}, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("scoped client reached owner policy: %v", err)
	}

	var visible []contract.FeatureCatalog
	if err := client.Call(ctx, "/v1/features-catalog", map[string]string{"schema": contract.FeatureVersion}, &visible); err != nil ||
		len(visible) != 1 || len(visible[0].Roots) != 1 || visible[0].Roots[0].ID != "project" ||
		!visible[0].Roots[0].FilesRead || visible[0].Roots[0].FilesWrite || visible[0].Roots[0].GitRead {
		t.Fatalf("scoped catalog exposed ungranted access: %+v, %v", visible, err)
	}
	write := fileFeatureRequest(t, catalog, "create")
	if err := client.Call(ctx, "/v1/features-write-submit", write, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("read-only grant allowed a write: %v", err)
	}
	read := fileFeatureRequest(t, catalog, "read")
	var operation contract.FeatureOperation
	if err := client.Call(ctx, "/v1/features-read-submit", read, &operation); err != nil || operation.Status != "queued" {
		t.Fatalf("granted project read was not accepted: %+v, %v", operation, err)
	}
	read.Root = "sibling"
	read.ID, err = read.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Call(ctx, "/v1/features-read-submit", read, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("sibling folder allowed: %v", err)
	}
	if _, err := client.AccessChoiceCatalog(ctx); !errors.Is(err, errAccessDenied) {
		t.Fatalf("scoped operator could retrieve owner resource choices: %v", err)
	}
	broad := policy
	broad.Rules = slices.Clone(policy.Rules)
	broad.Rules[0].Grants = slices.Clone(policy.Rules[0].Grants)
	broad.Rules[0].Grants[0] = contract.AccessGrant{Feature: "files.read", Scope: "all"}
	apply(broad)
	if err := client.Call(ctx, "/v1/features-read-submit", read, &operation); err != nil || operation.Status != "queued" {
		t.Fatalf("all approved folders did not include the worker's second root: %+v, %v", operation, err)
	}
	read.Root = "unpublished"
	read.ID, err = read.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Call(ctx, "/v1/features-read-submit", read, nil); err == nil {
		t.Fatal("all folders bypassed the worker's published folder list")
	}
	apply(policy)

	allowed := contract.Submission{ID: "allowed", Node: catalog.Target.Node, Profile: "lint"}
	if err := client.Call(ctx, "/v1/submit", allowed, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("unadvertised worker profile allowed: %v", err)
	}
	bundled := contract.SubmitRequest{Bundle: bundle, Submission: contract.Submission{
		ID: "authorized-bundle", Node: catalog.Target.Node, Target: catalog.Target,
		Root: "project", BundleHash: bundleDigest,
	}}
	if err := client.Call(ctx, "/v1/submit", bundled, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("bundle queued without worker delivery opt-in: %v", err)
	}
	catalog.WorkflowProfiles = []string{"lint", "private", "classic"}
	catalog.Apps = []contract.RemoteApp{
		{Profile: "lint", AppPresentation: contract.AppPresentation{Title: "Lint", Kind: contract.AppKindBackground}},
		{Profile: "private", AppPresentation: contract.AppPresentation{Title: "Private", Kind: contract.AppKindWeb, URL: "https://private.example.test"}},
	}
	catalog.WorkflowDelivery = true
	if err := destination.Call(ctx, "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	discovered, err := client.FeatureCatalog(ctx)
	if err != nil || len(discovered) != 1 || len(discovered[0].Apps) != 1 ||
		discovered[0].Apps[0].Profile != "lint" || len(discovered[0].WorkflowProfiles) != 0 {
		t.Fatalf("scoped app catalog did not preserve grant and profile privacy: %+v, %v", discovered, err)
	}

	installed, err := client.InstalledWorkflowCatalog(ctx)
	if err != nil || len(installed) != 1 || len(installed[0].WorkflowProfiles) != 1 ||
		installed[0].WorkflowProfiles[0] != "lint" || len(installed[0].Apps) != 0 {
		t.Fatalf("scoped workflow catalog exposed an ungranted profile: %+v, %v", installed, err)
	}

	app := contract.SubmitRequest{Submission: contract.Submission{
		ID: "authorized-app", Node: catalog.Target.Node, Target: catalog.Target, Profile: "lint",
	}}
	deniedApp := app
	deniedApp.ID, deniedApp.Profile = "denied-app", "private"
	if err := client.Call(ctx, "/v1/submit", deniedApp, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("ungranted app was not denied: %v", err)
	}
	deniedApp.Profile = "lint"
	deniedApp.Target.Fingerprint = Hash("another paired machine")
	if err := client.Call(ctx, "/v1/submit", deniedApp, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("app escaped its destination binding: %v", err)
	}
	rootless := bundled
	rootless.Root = ""
	if err := client.Call(ctx, "/v1/submit", rootless, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("bundle escaped its scoped root: %v", err)
	}
	unapproved := bundled
	unapproved.BundleHash = Hash("unapproved")
	if err := client.Call(ctx, "/v1/submit", unapproved, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("bundle escaped its exact digest: %v", err)
	}

	denied := contract.Submission{ID: "denied", Node: catalog.Target.Node, Profile: "private"}
	if err := client.Call(ctx, "/v1/submit", denied, nil); !errors.Is(err, errAccessDenied) {
		t.Fatalf("ungranted profile allowed: %v", err)
	}
	reverse := contract.Submission{ID: "reverse", Node: source.Node, Profile: "lint"}
	if err := destination.Call(ctx, "/v1/submit", reverse, nil); err == nil {
		t.Fatal("incoming worker granted outbound authority")
	}
	if err := sourceWorker.Call(ctx, "/v1/submit", allowed, nil); err == nil {
		t.Fatal("worker credentials used scoped client authority")
	}
	broker.mutex.Lock()
	queued := len(broker.state.Jobs)
	broker.mutex.Unlock()
	if queued != 0 {
		t.Fatalf("denied work reached the queue: %d jobs", queued)
	}

	var job contract.Job
	if err := client.Call(ctx, "/v1/submit", app, &job); err != nil ||
		job.Status != "queued" || job.Submission != app.Submission {
		t.Fatalf("granted app did not queue on its exact worker: %+v, %v", job, err)
	}
	if err := client.Call(ctx, "/v1/submit", bundled, &job); err != nil || job.Status != "queued" {
		t.Fatalf("permitted bundle did not queue: %+v, %v", job, err)
	}
	if err := client.Call(ctx, "/v1/submit", allowed, &job); err != nil || job.Status != "queued" {
		t.Fatalf("permitted work did not queue: %+v, %v", job, err)
	}
	assertScopedSignOutClosesLeases(t, broker, client, catalog.Target)
	apply(contract.AccessPolicy{Name: policy.Name, Rules: []contract.AccessRule{}})
	var assignment *contract.Job
	for range 3 {
		if err := destination.Call(ctx, "/v1/next", map[string]string{"session": Hash("worker-session")}, &assignment); err != nil || assignment != nil {
			t.Fatalf("worker received revoked job: %+v, %v", assignment, err)
		}
	}
	if err := owner.Call(ctx, "/v1/job", map[string]string{"id": allowed.ID}, &job); err != nil || job.Status != "failure" {
		t.Fatalf("revoked job did not record refusal: %+v, %v", job, err)
	}
}

func assertScopedSignOutClosesLeases(t *testing.T, broker *Broker, client *Client, target contract.FeatureTarget) {
	t.Helper()
	ctx := t.Context()
	web := contract.NetworkConnect{Schema: contract.NetworkVersion, Target: target, Address: "example.test:443"}
	var ticket contract.NetworkTicket
	if err := client.Call(ctx, "/v1/network-connect", web, &ticket); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	desktopCatalog := broker.desktopState().catalogs[target.Node]
	desktopCatalog.Epoch = broker.desktopState().epoch
	terminalEpoch := broker.terminalState().epoch
	broker.mutex.Unlock()

	desktop := desktopIntent(t, desktopCatalog)
	desktop.Mode = "view"
	desktop.ID, _ = desktop.Digest()
	if _, err := client.OpenDesktop(ctx, desktop); err != nil {
		t.Fatal(err)
	}
	terminal := contract.TerminalOpen{
		Schema: contract.TerminalVersion, Target: target, Epoch: terminalEpoch,
		Container: Hash("approved-container"), Shell: "/bin/sh", Nonce: Hash("fresh-sign-out-terminal"),
		Deadline: time.Now().Add(time.Minute), Columns: 80, Rows: 24,
	}
	terminal.ID, _ = terminal.Digest()
	if _, err := client.OpenTerminal(ctx, terminal); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	browserStream := broker.networkState().streams[ticket.ID]
	desktopRecord := broker.desktopState().records[desktop.ID]
	terminalRecord := broker.terminalState().records[terminal.ID]
	browserLive := browserStream != nil && broker.networkValid(browserStream)
	desktopLive := desktopRecord != nil && broker.desktopLease(desktopRecord) > 0
	terminalLive := terminalRecord != nil && broker.terminalLease(terminalRecord) > 0
	broker.mutex.Unlock()
	if !browserLive || !desktopLive || !terminalLive {
		t.Fatalf("leases were not live before sign-out: browser=%v desktop=%v terminal=%v", browserLive, desktopLive, terminalLive)
	}

	if err := client.Call(ctx, ScopedSignOutPath, struct{}{}, nil); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	browserCancelled, desktopClosed, terminalClosed := browserStream.context.Err() != nil, desktopRecord.close, terminalRecord.close
	broker.mutex.Unlock()
	if !browserCancelled || !desktopClosed || !terminalClosed {
		t.Fatalf("sign-out left active connections: browser cancelled=%v desktop closed=%v terminal closed=%v",
			browserCancelled, desktopClosed, terminalClosed)
	}
	if err := client.Call(ctx, "/v1/features-catalog", map[string]string{"schema": contract.FeatureVersion}, nil); err == nil {
		t.Fatal("signed-out session remained usable")
	}
}

func TestAccessPolicyPreviewAcceptsFullRuleCount(t *testing.T) {
	_, broker, owner, _ := testBroker(t)
	enroll := func(name string) contract.ConnectionMember {
		identity := remoteidentityMustNew(t)
		broker.state.Nodes[name] = Enrollment{TokenHash: Hash(name), MachineKey: identity.PublicKey}
		return contract.ConnectionMember{Node: name, Fingerprint: remoteidentity.Fingerprint(identity.PublicKey)}
	}
	source, destination := enroll("source"), enroll("destination")
	bundles := make([]string, 32)
	for index := range bundles {
		bundles[index] = Hash(fmt.Sprint(index))
	}
	policy := contract.AccessPolicy{Name: "network"}
	for index := range contract.MaxAccessRules {
		client := remoteidentityMustNew(t)
		policy.Rules = append(policy.Rules, contract.AccessRule{
			Source: source, Destination: destination, ClientKey: client.PublicKey, ClientTokenHash: Hash(fmt.Sprintf("client-%d", index)),
			Grants: []contract.AccessGrant{{Feature: "workflows.run", Bundles: bundles}},
		})
	}
	broker.state.AccessPolicy = &policy
	var preview struct {
		Previous *contract.AccessPolicy `json:"previous"`
		Policy   contract.AccessPolicy  `json:"policy"`
		Digest   string                 `json:"digest"`
	}
	if err := owner.Call(t.Context(), "/v1/access-policy-preview", accessPolicyChange{Policy: policy}, &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Previous == nil || len(preview.Previous.Rules) != len(policy.Rules) || len(preview.Policy.Rules) != len(policy.Rules) {
		t.Fatal("incomplete policy preview")
	}
}
