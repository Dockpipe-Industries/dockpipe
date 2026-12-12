package remotecmd

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure"
)

const previewProject = `{
  "secrets": {
    "environment": "development",
    "environments": {
      "development": {
        "resolver": "must-never-run",
        "requested_lease_seconds": 300,
        "bindings": {"TOKEN": "PRIVATE_REFERENCE", "OTHER": "OTHER_REFERENCE"}
      }
    }
  }
}`

const previewVault = "vault: environment\n"
const previewSelection = "forward_secrets: {environment: development, bindings: [TOKEN]}\n"

func TestForwardSecretsPlan(t *testing.T) {
	root := forwardingTestProject(t)
	selected := &secretenv.Selection{Environment: "development", Bindings: []string{"TOKEN"}}
	for _, test := range []struct {
		name   string
		source string
		cli    *secretenv.Selection
		want   *secretenv.Selection
		reject bool
	}{
		{name: "project defaults forward nothing", source: "name: ordinary"},
		{name: "worker local vault forwards nothing", source: previewVault},
		{name: "repeated ordinary imports", source: "imports: [" + strings.Repeat("common.yml,", contract.MaxBundleFiles) + "common.yml]"},
		{name: "imported forwarding", source: "imports: [other.yml]", reject: true},
		{name: "case-insensitive ordinary import", source: "imports: [Common.yml]"},
		{name: "case-insensitive imported forwarding", source: "imports: [Other.yml]", reject: true},
		{name: "YAML", source: previewVault + previewSelection, want: selected},
		{name: "CLI", source: previewVault, cli: selected, want: selected},
		{name: "conflict", source: previewVault + previewSelection, cli: selected, reject: true},
		{name: "wrong mode", source: "vault: none", cli: selected, reject: true},
		{name: "missing binding", source: previewVault, cli: &secretenv.Selection{Environment: "development", Bindings: []string{"MISSING"}}, reject: true},
		{name: "unknown environment", source: previewVault, cli: &secretenv.Selection{Environment: "missing", Bindings: []string{"TOKEN"}}, reject: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			bundle := &contract.Bundle{
				WorkflowFile: "config.yml",
				Files: []contract.BundleFile{
					{Path: "common.yml", Data: []byte("name: common")},
					{Path: "other.yml", Data: []byte(previewVault + previewSelection)},
					{Path: "config.yml", Data: []byte(test.source)},
				},
			}

			plan, err := planForwarding(bundle, root, test.cli)
			var got *secretenv.Selection
			if plan != nil {
				got = &plan.selection
				if !reflect.DeepEqual(plan.request.Bindings, map[string]string{"TOKEN": "PRIVATE_REFERENCE"}) {
					t.Fatalf("plan did not retain only the selected binding: %#v", plan.request.Bindings)
				}
			}
			if (err != nil) != test.reject || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("selection = %#v, error = %v", got, err)
			}
		})
	}
}

func TestForwardSecretsPreviewAndReview(t *testing.T) {
	root := forwardingTestProject(t)
	workflow := filepath.Join(root, "config.yml")
	writeForwardingFixture(t, workflow, previewVault+previewSelection)

	fingerprint := strings.Repeat("a", 64)
	generation := strings.Repeat("b", 64)
	args := []string{"submit", "--node", "worker", "--id", "job", "--workdir", root,
		"--workflow-file", "config.yml", "--state", t.TempDir(), "--auth", "never", "--expected-fingerprint", fingerprint}
	partial := runForwardingPreview(t, append(slices.Clone(args), "--dry-run"))
	if partial.RequestedLeaseSeconds != 300 || !validForwardingDigest(partial.BindingGrant) || partial.SenderScope != "" || partial.ForwardSecrets == nil {
		t.Fatalf("incomplete forwarding review: %#v", partial)
	}
	exact := append(slices.Clone(args), "--expected-generation", generation)
	unavailable := runForwardingPreview(t, append(slices.Clone(exact), "--dry-run"))
	if unavailable.BindingGrant != partial.BindingGrant || unavailable.SenderScope != "" || unavailable.SenderScopeError == "" {
		t.Fatalf("unavailable resolver affected worker grant or did not explain the missing scope: %#v", unavailable)
	}

	hook := installForwardingResolver(t, root, "exit 1\n")
	approved := runForwardingPreview(t, append(slices.Clone(exact), "--dry-run"))
	if approved.BindingGrant != partial.BindingGrant || !validForwardingDigest(approved.SenderScope) {
		t.Fatalf("generation affected worker grant or sender scope missing: %#v", approved)
	}
	otherJob := append(slices.Clone(exact), "--id", "second-job", "--dry-run")
	if again := runForwardingPreview(t, otherJob); again.SenderScope != approved.SenderScope {
		t.Fatalf("unique job ID changed the sender scope: %#v", again)
	}

	writeForwardingFixture(t, hook, "exit 2\n")
	changed := runForwardingPreview(t, append(slices.Clone(exact), "--dry-run"))
	if changed.BindingGrant != partial.BindingGrant || changed.SenderScope == approved.SenderScope {
		t.Fatalf("provider source change did not invalidate only sender review: %#v", changed)
	}
	err := Run(append(slices.Clone(exact), "--approve-forward", approved.SenderScope), nil)
	if err == nil || !strings.Contains(err.Error(), "scope changed") {
		t.Fatalf("stale scope reached the broker: %v", err)
	}

	writeForwardingFixture(t, workflow, previewVault)
	ordinary := runForwardingPreview(t, append(slices.Clone(exact), "--dry-run", "--no-vault"))
	if ordinary.BindingGrant != "" || ordinary.SenderScope != "" || ordinary.ForwardSecrets != nil {
		t.Fatalf("ordinary worker-local vault was converted to forwarding: %#v", ordinary)
	}
	cli := append(slices.Clone(exact), "--secret-environment", "development", "--forward-binding", "TOKEN", "--dry-run")
	explicit := runForwardingPreview(t, cli)
	if !reflect.DeepEqual(explicit.ForwardSecrets, approved.ForwardSecrets) || !validForwardingDigest(explicit.SenderScope) {
		t.Fatalf("CLI forwarding did not select the same bindings as YAML: %#v", explicit)
	}
}

func TestForwardSecretsBlocksDeliveryBeforeBroker(t *testing.T) {
	root := forwardingTestProject(t)
	writeForwardingFixture(t, filepath.Join(root, "config.yml"), previewVault+previewSelection)
	args := []string{"submit", "--node", "worker", "--id", "job", "--workdir", root,
		"--workflow-file", "config.yml", "--state", t.TempDir(), "--auth", "never"}
	exact := append(slices.Clone(args), "--expected-fingerprint", strings.Repeat("a", 64), "--expected-generation", strings.Repeat("b", 64))

	for _, test := range []struct {
		args []string
		want string
	}{
		{args: args, want: "requires --expected-fingerprint"},
		{args: exact, want: "requires --approve-forward"},
		{args: append(slices.Clone(exact), "--no-vault"), want: "injection opt-out"},
		{args: append(slices.Clone(exact), "--expected-root", "grant"), want: "workflow root grants"},
		{args: append(slices.Clone(exact), "--artifact", "result"), want: "cannot include groups, artifacts"},
		{args: append(slices.Clone(exact), "--reuse-forward", "--lease", "1s"), want: "cannot be combined"},
		{args: append(slices.Clone(exact), "--approve-forward", strings.Repeat("b", 64), "--lease", "0s"), want: "whole-second duration"},
		{args: append(slices.Clone(exact), "--approve-forward", strings.Repeat("b", 64), "--lease", "1500ms"), want: "whole-second duration"},
	} {
		err := Run(test.args, nil)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("expected %q before opening the broker, got: %v", test.want, err)
		}
	}

	t.Setenv("DOCKPIPE_VAULT_INJECT", "off")
	if err := Run(exact, nil); err == nil || !strings.Contains(err.Error(), "injection opt-out") {
		t.Fatalf("expected provider injection preference to block forwarding: %v", err)
	}
	err := Run([]string{"terminal", "--forward-binding", "TOKEN"}, nil)
	if err == nil || !strings.Contains(err.Error(), "requires remote submit") {
		t.Fatalf("interactive terminal accepted forwarding flags: %v", err)
	}
}

func TestForwardSecretsTerminalPreview(t *testing.T) {
	args := []string{"submit", "--node", "worker", "--id", "job", "--workdir", forwardingTestProject(t),
		"--state", t.TempDir(), "--auth", "never", "--expected-fingerprint", strings.Repeat("a", 64),
		"--secret-environment", "development", "--forward-binding", "TOKEN", "--dry-run"}
	command := append(slices.Clone(args), "--terminal-command", "/usr/bin/test", "--terminal-arg=-n", "--terminal-arg", "one arg")
	if err := Run(command, nil); err == nil || !strings.Contains(err.Error(), "requires --expected-root") {
		t.Fatalf("terminal command was reviewed without a root grant: %v", err)
	}
	command = append(command, "--expected-root", "terminal")
	preview := runForwardingPreview(t, command)
	if !validForwardingDigest(preview.BindingGrant) ||
		!reflect.DeepEqual(preview.TerminalArgv, []string{"/usr/bin/test", "-n", "one arg"}) ||
		preview.Submission.Root != "terminal" || preview.ForwardSecrets == nil {
		t.Fatalf("terminal command scope differs from the requested argv and grant: %#v", preview)
	}
}

func TestForwardSecretsResolverReceivesOnlySelectedBindings(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("the synthetic resolver uses the existing Bash hook contract")
	}
	root := forwardingTestProject(t)
	installForwardingResolver(t, root, `
IFS= read -r input || true
case "$input" in
  *OTHER_REFERENCE*) exit 1 ;;
  *PRIVATE_REFERENCE*) ;;
  *) exit 1 ;;
esac
printf '%s' '{"schema":"dockpipe.secret-environment/v1","values":{"TOKEN":"synthetic-value"}}'
`)
	bundle := &contract.Bundle{WorkflowFile: "config.yml", Files: []contract.BundleFile{
		{Path: "config.yml", Data: []byte(previewVault + previewSelection)},
	}}
	plan, err := planForwarding(bundle, root, nil)
	if err != nil || plan == nil {
		t.Fatalf("binding selection could not be planned: %v", err)
	}
	submission := contract.Submission{}
	scope, err := plan.scope(submission)
	if err != nil {
		t.Fatal(err)
	}
	values, err := plan.resolve(context.Background(), submission, scope)
	if err != nil || !reflect.DeepEqual(values, map[string]string{"TOKEN": "synthetic-value"}) {
		t.Fatalf("selected synthetic value was not resolved: %v", err)
	}
}

type forwardingPreview struct {
	RequestedLeaseSeconds int                  `json:"requested_lease_seconds"`
	Submission            contract.Submission  `json:"submission"`
	BindingGrant          string               `json:"binding_grant"`
	SenderScope           string               `json:"sender_scope"`
	SenderScopeError      string               `json:"sender_scope_error"`
	ForwardSecrets        *secretenv.Selection `json:"forward_secrets"`
	TerminalArgv          []string             `json:"terminal_argv"`
}

func runForwardingPreview(t *testing.T, args []string) forwardingPreview {
	t.Helper()
	t.Setenv("DOCKPIPE_VAULT_INJECT", "1")
	file, err := os.CreateTemp(t.TempDir(), "preview")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stdout := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = stdout }()
	if err := Run(args, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	encoded, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "PRIVATE_REFERENCE") || strings.Contains(string(encoded), "OTHER_REFERENCE") ||
		strings.Contains(string(encoded), "must-never-run") {
		t.Fatal("preview contains provider metadata")
	}
	var preview forwardingPreview
	if err := json.Unmarshal(encoded, &preview); err != nil {
		t.Fatal(err)
	}
	return preview
}

func forwardingTestProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("DOCKPIPE_VAULT_INJECT", "1")
	writeForwardingFixture(t, filepath.Join(root, "dockpipe.config.json"), previewProject)
	return root
}

func installForwardingResolver(t *testing.T, root, script string) string {
	t.Helper()
	store, err := infrastructure.PackagesResolversDir(root)
	if err != nil {
		t.Fatal(err)
	}
	resolver := filepath.Join(store, "must-never-run")
	if err := os.MkdirAll(resolver, 0700); err != nil {
		t.Fatal(err)
	}
	writeForwardingFixture(t, filepath.Join(resolver, "profile"), "DOCKPIPE_SECRET_ENVIRONMENT_RESOLVE=resolve.sh\n")
	hook := filepath.Join(resolver, "resolve.sh")
	writeForwardingFixture(t, hook, script)
	return hook
}

func writeForwardingFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}
