//go:build linux && (amd64 || arm64)

package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure"
	projectmodel "dockpipe/src/lib/model/project"
)

// The real Linux client deliberately ignores HOME when locating the account's
// authority. Replace only this lookup at build time so no test invocation can
// contact the workstation broker. The kernel peer checks and IPC stay intact.
func buildBindingSender(t *testing.T, socketDirectory string) string {
	t.Helper()
	build := privateTestDirectory(t)
	source := filepath.Join(build, "directory_unix.go")
	lookup := "package osauth\n\nfunc securityDirectory() (string, error) {\n\treturn " +
		strconv.Quote(socketDirectory) + ", nil\n}\n"
	if err := os.WriteFile(source, []byte(lookup), 0600); err != nil {
		t.Fatal(err)
	}

	original, err := filepath.Abs("../osauth/directory_unix.go")
	if err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(build, "overlay.json")
	if err := WritePrivate(overlay, map[string]map[string]string{"Replace": {original: source}}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	binary := filepath.Join(build, "dockpipe")
	command := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-overlay", overlay, "-o", binary, "dockpipe/src/cmd")
	command.Env = append(os.Environ(), "GOPROXY=off")
	command.WaitDelay = time.Second
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build isolated sender: %v\n%s", err, output)
	}
	return binary
}

func bindingSenderProject(t *testing.T, verify string) string {
	t.Helper()
	root := privateTestDirectory(t)
	config := domain.DockpipeProjectConfig{}
	config.Secrets.Environments = map[string]projectmodel.SecretEnvironment{
		"development": {
			Resolver: "synthetic",
			Bindings: map[string]string{"TOKEN": "selected-reference", "OTHER": "excluded-reference"},
		},
	}
	if err := WritePrivate(filepath.Join(root, domain.DockpipeProjectConfigFileName), config); err != nil {
		t.Fatal(err)
	}

	store, err := infrastructure.PackagesResolversDir(root)
	if err != nil {
		t.Fatal(err)
	}
	resolver := filepath.Join(store, "synthetic")
	if err := os.MkdirAll(resolver, 0700); err != nil {
		t.Fatal(err)
	}

	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(resolver, "profile"), "DOCKPIPE_SECRET_ENVIRONMENT_RESOLVE=resolve.sh\n")
	write(filepath.Join(resolver, "resolve.sh"), `
set -eu
printf x >> resolutions
IFS= read -r input || true
case "$input" in
    *excluded-reference*) exit 1 ;;
    *selected-reference*) printf '%s' "$SYNTHETIC_RESPONSE" ;;
    *) exit 1 ;;
esac
`)
	write(filepath.Join(root, "verify.sh"), "#!/bin/sh\n"+verify)
	workflow := "name: check\nvault: environment\ndocker_preflight: false\nsteps:\n  - kind: host\n    run: verify.sh\n"
	write(filepath.Join(root, "cli.yml"), workflow)
	write(filepath.Join(root, "yaml.yml"), workflow+"forward_secrets: {environment: development, bindings: [TOKEN]}\n")
	return root
}

type bindingReview struct {
	Grant string `json:"binding_grant"`
	Scope string `json:"sender_scope"`
}

func TestBindingSenderCandidate(t *testing.T) {
	workerCLI := os.Getenv("DOCKPIPE_TEST_BINDING_CLI")
	if !filepath.IsAbs(workerCLI) {
		t.Skip("set DOCKPIPE_TEST_BINDING_CLI to the absolute candidate executable")
	}

	broker, admin, _, config, workerRoot, permissions, catalog := featureFixture(t)
	directory, platform, _ := startTestSecurityIPC(t, broker)
	senderCLI := buildBindingSender(t, directory)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	t.Setenv("DOCKPIPE_PACKAGES_ROOT", "")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	admin.protectLocalOperator(config.BrokerKey, func(ctx context.Context, request SecurityRequest) (SecurityResponse, error) {
		return callSecurityAt(ctx, directory, request)
	})
	if _, err := admin.securityCall(ctx, SecurityRequest{Action: "unlock"}); err != nil {
		t.Fatal(err)
	}
	state := filepath.Dir(broker.path)
	operator := map[string]string{
		"schema": contract.Version, "endpoint": admin.Endpoint,
		"listen": strings.TrimPrefix(admin.Endpoint, "http://"), "token": admin.Token,
	}
	if err := WritePrivate(filepath.Join(state, "operator.json"), operator); err != nil {
		t.Fatal(err)
	}

	value, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	response, err := json.Marshal(secretenv.Response{Schema: secretenv.Schema, Values: map[string]string{"TOKEN": value}})
	if err != nil {
		t.Fatal(err)
	}
	verify := `set -eu
test -z "${OTHER+x}"
test -z "${SYNTHETIC_RESPONSE+x}"
digest=$(printf '%s' "$TOKEN" | sha256sum)
test "${digest%% *}" = ` + Hash(value) + `
printf '%s' "$TOKEN"
printf '%s' "$TOKEN" >&2
`
	project := bindingSenderProject(t, verify)
	submit := func(t *testing.T, args []string, resolve bool, result any) {
		t.Helper()
		command := exec.CommandContext(ctx, senderCLI, append([]string{"remote", "submit"}, args...)...)
		command.Dir = project
		command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + project, "DOCKPIPE_GLOBAL_ROOT=" + project,
			"DOCKPIPE_SYSTEM_ROOT=" + project, "CI=true"}
		if resolve {
			command.Env = append(command.Env, "SYNTHETIC_RESPONSE="+string(response))
		}
		command.WaitDelay = time.Second
		var stderr bytes.Buffer
		command.Stderr = &stderr
		output, err := command.Output()
		for _, forbidden := range []string{value, "selected-reference", "excluded-reference"} {
			if bytes.Contains(output, []byte(forbidden)) || strings.Contains(stderr.String(), forbidden) {
				t.Fatal("sender output disclosed provider data")
			}
		}
		if err != nil {
			t.Fatalf("remote submit: %v\n%s", err, stderr.String())
		}
		if err := json.Unmarshal(output, result); err != nil {
			t.Fatal(err)
		}
	}

	permissions.Roots[0].Path, err = filepath.EvalSymlinks(permissions.Roots[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	permissions.Roots[0].Terminal = true
	permissions.TerminalProfile = &TerminalProfile{Executable: "/bin/sh"}
	if err := WritePrivate(filepath.Join(workerRoot, "features.json"), permissions); err != nil {
		t.Fatal(err)
	}
	terminalRoot := permissions.Roots[0]
	if err := os.WriteFile(filepath.Join(terminalRoot.Path, "terminal-grant"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	terminalCheck := verify + "test -f terminal-grant\n"

	config.Delivery = &contract.DeliveryPermission{TimeoutSeconds: 10}
	selection := []string{"--secret-environment", "development", "--forward-binding", "TOKEN"}
	cases := []struct {
		name string
		args []string
	}{
		{"yaml", []string{"--workflow-file", "yaml.yml", "--include", "verify.sh"}},
		{"cli", append(slices.Clone(selection), "--workflow-file", "cli.yml", "--include", "verify.sh")},
		{"terminal", append(slices.Clone(selection), "--expected-root", terminalRoot.ID,
			"--terminal-command", "/bin/sh", "--terminal-arg=-c", "--terminal-arg", terminalCheck)},
	}
	for index := range cases {
		entry := &cases[index]
		entry.args = append(entry.args, "--workdir", project, "--state", state, "--auth", "never",
			"--node", config.Node, "--expected-fingerprint", catalog.Target.Fingerprint)
		var preview bindingReview
		submit(t, append(slices.Clone(entry.args), "--id", entry.name, "--dry-run"), false, &preview)
		if preview.Grant == "" || preview.Scope != "" {
			t.Fatal("partial preview must expose only the worker grant")
		}
		config.BindingGrants = append(config.BindingGrants, preview.Grant)
	}

	// Inspect only test-owned roots, after the worker has flushed its final journal.
	defer checkBindingFiles(t, value, directory, project, state, workerRoot, terminalRoot.Path,
		os.Getenv("HOME"), os.Getenv("DOCKPIPE_GLOBAL_ROOT"))

	done := make(chan error, 1)
	go func() {
		done <- runWorker(ctx, workerRoot, workerCLI, config, true, nil, localWorkerOptions{})
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("paired test worker did not stop")
		}
	}()

	var generation string
	for generation == "" {
		catalogs, err := admin.InstalledWorkflowCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) == 1 && catalogs[0].WorkflowDelivery {
			generation = catalogs[0].Target.Generation
			break
		}
		pause(ctx, 50*time.Millisecond)
	}

	for index, entry := range cases {
		t.Run(entry.name, func(t *testing.T) {
			args := append(entry.args, "--expected-generation", generation)
			first := append(slices.Clone(args), "--id", entry.name)
			var preview bindingReview
			submit(t, append(slices.Clone(first), "--dry-run"), false, &preview)
			if preview.Scope == "" || preview.Grant != config.BindingGrants[index] {
				t.Fatal("live preview did not retain the approved worker grant")
			}

			platform.mutex.Lock()
			before := platform.authCalls
			platform.mutex.Unlock()

			resolutions := filepath.Join(project, "resolutions")
			if err := os.WriteFile(resolutions, nil, 0600); err != nil {
				t.Fatal(err)
			}

			approved := append(first, "--approve-forward", preview.Scope, "--lease", "1m")
			var job contract.Job
			submit(t, approved, true, &job)
			waitForBindingJob(t, ctx, admin, entry.name, preview.Grant)

			// Both subsequent sender processes lack the synthetic provider value.
			var duplicate contract.Job
			submit(t, approved, false, &duplicate)
			if duplicate.Submission != job.Submission || duplicate.Status != "success" {
				t.Fatal("same-ID retry did not recover the completed job")
			}
			second := entry.name + "-reuse"
			submit(t, append(args, "--id", second, "--reuse-forward"), false, &job)
			waitForBindingJob(t, ctx, admin, second, preview.Grant)

			platform.mutex.Lock()
			approvals := platform.authCalls - before
			platform.mutex.Unlock()
			calls, err := os.ReadFile(resolutions)
			if err != nil || len(calls) != 1 || approvals != 1 {
				t.Fatal("expected one native approval and provider resolution per operation", err)
			}
		})
	}
}

func waitForBindingJob(t *testing.T, ctx context.Context, client *Client, id, grant string) {
	t.Helper()
	var job contract.Job
	for job.Result == nil {
		pause(ctx, 100*time.Millisecond)
		if err := client.Call(ctx, "/v1/job", map[string]string{"id": id}, &job); err != nil {
			t.Fatal(err)
		}
	}
	if job.ID != id || job.BindingGrant != grant || job.Status != "success" || job.Result.ExitCode != 0 ||
		job.Result.Log != "" || len(job.Result.Artifacts) != 0 {
		t.Fatalf("incorrect delivery or non-private result, status %s, exit %d", job.Status, job.Result.ExitCode)
	}
}

func checkBindingFiles(t *testing.T, value string, roots ...string) {
	t.Helper()
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			contents, err := os.ReadFile(path)
			if bytes.Contains(contents, []byte(value)) {
				t.Errorf("synthetic binding persisted in %s", path)
			}
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
}
