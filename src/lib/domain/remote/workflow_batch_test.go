package remote

import (
	"strings"
	"testing"
	"time"
)

func TestWorkflowBatchGrantIsolation(t *testing.T) {
	digest := strings.Repeat("a", 64)
	grant := AccessGrant{Feature: BatchFeature, Bundles: []string{digest}}
	rule := AccessRule{
		Source:      ConnectionMember{Node: "source", Fingerprint: digest},
		Destination: ConnectionMember{Node: "worker", Fingerprint: digest},
		ClientKey:   strings.Repeat("A", 43), ClientTokenHash: digest,
		Grants: []AccessGrant{grant},
	}
	policy := AccessPolicy{Name: "test", Rules: []AccessRule{rule}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	if grant.AllowsWorkflow(Submission{BundleHash: digest}) {
		t.Fatal("ordinary submission inherited batch permission")
	}

	ordinary := AccessGrant{Feature: "workflows.run", Bundles: []string{digest}}
	other := rule
	other.Destination.Node = "second"
	other.Grants = []AccessGrant{ordinary}
	for _, rules := range [][]AccessRule{{rule, other}, {other, rule}} {
		policy.Rules = rules
		if policy.Validate() == nil {
			t.Fatal("mixed authority across destinations")
		}
	}

	for _, invalid := range []AccessGrant{
		{Feature: BatchFeature, Scope: "all"},
		{Feature: BatchFeature, Profiles: []string{"test"}},
		{Feature: BatchFeature, Bundles: []string{"*"}},
	} {
		if invalid.valid() {
			t.Fatal("accepted unpinned batch scope")
		}
	}
}

func TestWorkflowBatchPlainHostOnly(t *testing.T) {
	const valid = "name: fixture\nvault: none\nsteps:\n  - kind: host\n    cmd: echo fixture\n"
	if err := validateBatchWorkflow([]byte(valid)); err != nil {
		t.Fatal(err)
	}

	alias := strings.Replace(valid, "cmd:", "command:", 1)
	if err := validateBatchWorkflow([]byte(alias)); err != nil {
		t.Fatalf("host command alias rejected: %v", err)
	}

	for _, invalid := range []string{
		strings.Replace(valid, "cmd: echo fixture", "command: ''", 1),
		strings.Replace(valid, "vault: none", "vault: op", 1),
		strings.Replace(valid, "kind: host", "kind: container", 1),
		valid + "    is_blocking: false\n",
		valid + "inputs:\n  target: {value: dynamic}\n",
		valid + "imports: [other.yml]\n",
		valid + "dependencies:\n  host:\n    - id: test\n",
	} {
		if validateBatchWorkflow([]byte(invalid)) == nil {
			t.Errorf("accepted unsupported workflow %q", invalid)
		}
	}
}

func TestWorkflowBatchLimits(t *testing.T) {
	now := time.Now()
	digest := strings.Repeat("a", 64)
	job := Submission{
		ID: "test", Node: "worker", BundleHash: digest,
		Target: FeatureTarget{Node: "worker", Fingerprint: digest, Generation: digest},
	}
	plan := WorkflowBatch{
		ClientKey: strings.Repeat("A", 43), Jobs: []Submission{job},
		PerWorker: 1, ExpiresAt: now.Add(12 * time.Hour),
	}
	if err := plan.Validate(now); err != nil {
		t.Fatal(err)
	}

	for _, change := range []func(*WorkflowBatch){
		func(p *WorkflowBatch) { p.ClientKey = strings.Repeat("!", 43) },
		func(p *WorkflowBatch) { p.ClientKey = strings.Repeat("A", 42) + "B" },
		func(p *WorkflowBatch) { p.ExpiresAt = now },
		func(p *WorkflowBatch) { p.ExpiresAt = p.ExpiresAt.Add(time.Second) },
		func(p *WorkflowBatch) { p.Jobs = []Submission{job, job} },
		func(p *WorkflowBatch) { p.Jobs = nil },
		func(p *WorkflowBatch) { p.PerWorker = 2 },
	} {
		changed := plan
		change(&changed)
		if changed.Validate(now) == nil {
			t.Fatal("accepted invalid batch limits")
		}
	}
}
