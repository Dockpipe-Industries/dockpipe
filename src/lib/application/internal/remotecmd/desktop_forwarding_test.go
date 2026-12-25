package remotecmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
)

func TestBrokerForwardReviewedProject(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("synthetic resolver requires Bash")
	}

	root := forwardingTestProject(t)
	source := previewVault + previewSelection
	writeForwardingFixture(t, filepath.Join(root, "config.yml"), source)
	hook := installForwardingResolver(t, root, `
printf '%s' '{"schema":"dockpipe.secret-environment/v1","values":{"TOKEN":"synthetic"}}'
`)
	preview := runForwardingPreview(t, []string{
		"submit", "--node", "worker", "--id", "job", "--workdir", root,
		"--workflow-file", "config.yml", "--state", t.TempDir(), "--auth", "never",
		"--expected-fingerprint", strings.Repeat("a", 64), "--expected-generation", strings.Repeat("b", 64), "--dry-run",
	})

	// The caller has neither the reviewed project configuration nor a resolver.
	options := forwardingOptions{brokerScope: preview.SenderScope}
	plan, err := options.deliveryPlan(&contract.Bundle{
		WorkflowFile: "config.yml",
		Files:        []contract.BundleFile{{Path: "config.yml", Data: []byte(source)}},
	}, t.TempDir())
	if err != nil || plan == nil || plan.resolver != "" || plan.request.Bindings != nil {
		t.Fatal("sender depended on provider metadata", err)
	}

	policy, err := desktopForwardingPolicy(root, preview.SenderScope)
	if err != nil {
		t.Fatal(err)
	}
	job := preview.Submission
	job.BindingGrant = preview.BindingGrant
	job.ID = "another"
	resolve, err := policy.Review(job, plan.selection)
	if err != nil {
		t.Fatal(err)
	}
	values, err := resolve(t.Context())
	if err != nil || values["TOKEN"] != "synthetic" {
		t.Fatal("desktop resolver failed", err)
	}

	changed := job
	changed.Target.Generation = strings.Repeat("c", 64)
	if _, err := policy.Review(changed, plan.selection); err == nil {
		t.Fatal("accepted a different worker generation")
	}
	changed = job
	changed.BundleHash = strings.Repeat("d", 64)
	if _, err := policy.Review(changed, plan.selection); err == nil {
		t.Fatal("accepted a different workflow")
	}

	writeForwardingFixture(t, hook, "exit 1\n")
	if _, err := resolve(t.Context()); err == nil || !strings.Contains(err.Error(), "scope unavailable") {
		t.Fatal("changed hook was not rejected before execution")
	}

	t.Setenv("DOCKPIPE_VAULT_INJECT", "off")
	if _, err := desktopForwardingPolicy(root, preview.SenderScope); err == nil {
		t.Fatal("ignored desktop opt-out")
	}
}

func TestBrokerForwardFlags(t *testing.T) {
	scope := strings.Repeat("a", 64)
	for _, args := range [][]string{
		{"worker", "--local-bindings-for", "1000"},
		{"worker", "--local-bindings-for", "", "--allow-binding-grant", scope},
		{"serve", "--forward-local"},
		{"serve", "--forward-enroll"},
		{"serve", "--forward-enroll=false", "--forward-project", t.TempDir(), "--forward-scope", scope},
		{"serve", "--forward-enroll", "--forward-approver", scope, "--forward-project", t.TempDir(), "--forward-scope", scope},
		{"serve", "--forward-enroll", "--forward-biometric", scope, "--forward-project", t.TempDir(), "--forward-scope", scope},
		{"serve", "--forward-approver", "invalid"},
		{"serve", "--forward-pam"},
		{"serve", "--trusted-phone-auth", "--forward-enroll"},
		{"serve", "--approval-host", "host", "--trusted-phone-auth", "--forward-approver", scope},
		{"serve", "--approval-host", "host", "--trusted-phone-auth", "--forward-enroll", "--forward-pam"},
		{"serve", "--approval-host", "host", "--trusted-phone-auth", "--forward-enroll", "--allow-network-approvals"},
		{"serve", "--forward-biometric", scope},
		{"serve", "--forward-approver", scope, "--forward-biometric", ""},
		{"serve", "--forward-approver", scope, "--forward-biometric", "bad"},
		{"forward-approve"},
		{"forward-deny", "--review-digest", "invalid"},
		{"serve", "--forward-project", "relative", "--forward-scope", scope},
		{"serve", "--forward-project", t.TempDir()},
		{"serve", "--forward-scope", scope},
		{"submit", "--broker-forward", scope, "--terminal-command", "/bin/true"},
		{"submit", "--workflow-file", "config.yml", "--broker-forward", ""},
		{"submit", "--workflow-file", "config.yml", "--broker-forward", scope, "--reuse-forward"},
		{"submit", "--workflow-file", "config.yml", "--broker-forward", scope, "--approve-forward", scope},
		{"submit", "--workflow-file", "config.yml", "--broker-forward", scope, "--lease", "5m"},
	} {
		if err := Run(args, nil); err == nil || !strings.Contains(err.Error(), "forward") && !strings.Contains(err.Error(), "local-bindings-for") {
			t.Fatalf("unexpected validation for %v: %v", args, err)
		}
	}
}

// TestDesktopForwardInstalledResolver is opt-in. Use a disposable project
// with a single non-sensitive qualification field. Report only pass/fail.
func TestDesktopForwardInstalledResolver(t *testing.T) {
	root := os.Getenv("DOCKPIPE_TEST_BINDING_PROJECT")
	if root == "" {
		t.Skip("set DOCKPIPE_TEST_BINDING_PROJECT to a disposable absolute project")
	}

	selection := secretenv.Selection{Environment: "qualification", Bindings: []string{"CHECK_FIELD"}}
	plan, err := projectBindingPlan(root, &selection)
	if err != nil {
		t.Fatal("qualification configuration unavailable")
	}
	job := contract.Submission{Node: "fixture", ID: "check", BundleHash: strings.Repeat("c", 64)}
	scope, err := plan.scope(job)
	if err != nil {
		t.Fatal("installed provider unavailable")
	}
	policy, err := desktopForwardingPolicy(root, scope)
	if err != nil {
		t.Fatal("desktop policy unavailable")
	}
	resolve, err := policy.Review(job, selection)
	if err != nil {
		t.Fatal("desktop review failed")
	}

	values, err := resolve(t.Context())
	defer clear(values)
	if err != nil || len(values) != 1 || values["CHECK_FIELD"] == "" {
		t.Fatal("provider did not return the single requested field")
	}
}
