//go:build linux || darwin

package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
)

type bindingFixture struct {
	broker      *Broker
	sender      *Client
	worker      *Client
	config      contract.WorkerConfig
	root        string
	directory   string
	platform    *securityFixturePlatform
	stop        func()
	job         contract.Submission
	bundle      contract.Bundle
	selection   secretenv.Selection
	resolutions int
	value       string
}

func newBindingFixture(t *testing.T, bundle contract.Bundle) *bindingFixture {
	t.Helper()
	broker, admin, worker, config, root, permissions, catalog := featureFixture(t)
	directory, platform, stop := startTestSecurityIPC(t, broker)
	admin.protectLocalOperator(config.BrokerKey, func(ctx context.Context, request SecurityRequest) (SecurityResponse, error) {
		return callSecurityAt(ctx, directory, request)
	})
	if _, err := admin.securityCall(t.Context(), SecurityRequest{Action: "unlock"}); err != nil {
		t.Fatal(err)
	}

	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	job := contract.Submission{ID: "first", Node: config.Node, BundleHash: digest, Target: catalog.Target}
	if len(bundle.TerminalArgv) != 0 {
		permissions.Roots[0].Path, err = filepath.EvalSymlinks(permissions.Roots[0].Path)
		if err != nil {
			t.Fatal(err)
		}
		permissions.Roots[0].Terminal = true
		permissions.TerminalProfile = &TerminalProfile{Executable: "/bin/sh"}
		job.Root = permissions.Roots[0].ID
		if err := WritePrivate(filepath.Join(root, "features.json"), permissions); err != nil {
			t.Fatal(err)
		}
	}
	job.Target.Generation = Hash("instance" + permissionFingerprint(permissions))
	selection := secretenv.Selection{Environment: "development", Bindings: []string{"TOKEN"}}
	job.BindingGrant = BindingGrant(job, selection)
	config.Delivery = &contract.DeliveryPermission{TimeoutSeconds: 10}
	config.BindingGrants = []string{job.BindingGrant}
	catalog = permissions.catalog(job.Target)
	advertiseWorkflowGrants(&catalog, config)
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	value, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	return &bindingFixture{
		broker: broker, sender: admin, worker: worker, config: config, root: root,
		directory: directory, platform: platform, stop: stop, job: job, bundle: bundle,
		selection: selection, value: value,
	}
}

func (f *bindingFixture) authorize(ctx context.Context, duration time.Duration, reuse bool) error {
	return AuthorizeForwarding(ctx, f.sender, f.job, f.selection, Hash("synthetic-project-and-provider"),
		duration, reuse, func(context.Context) (map[string]string, error) {
			f.resolutions++
			return map[string]string{"TOKEN": f.value}, nil
		})
}

func (f *bindingFixture) assign(t *testing.T) contract.Job {
	t.Helper()
	request := contract.SubmitRequest{Submission: f.job, Bundle: &f.bundle}
	if err := f.sender.Call(t.Context(), "/v1/submit", request, nil); err != nil {
		t.Fatal(err)
	}
	session, err := Secret()
	if err != nil {
		t.Fatal(err)
	}
	var job contract.Job
	if err := f.worker.Call(t.Context(), "/v1/next", map[string]string{"session": session}, &job); err != nil {
		t.Fatal(err)
	}
	if job.Submission != f.job || job.Status != "running" {
		t.Fatal("worker did not receive the authorized assignment")
	}
	return job
}

func (f *bindingFixture) complete(t *testing.T, job contract.Job, result contract.Result) {
	t.Helper()
	request := map[string]any{"id": job.ID, "session": job.Session, "result": result}
	if err := f.worker.Call(t.Context(), "/v1/result", request, nil); err != nil {
		t.Fatal(err)
	}
}

func syntheticTerminal() contract.Bundle {
	return contract.Bundle{TerminalArgv: []string{"/bin/sh", "-c", `test -n "$TOKEN" && test -z "$OTHER" && echo "$TOKEN"`}}
}

// Run the second and third requests in fresh client processes. Neither gets
// the first client's memory, a provider hook or the resolved synthetic value.
func TestBindingReuseClient(t *testing.T) {
	if os.Getenv("DOCKPIPE_TEST_REUSE_CLIENT") != "1" {
		return
	}
	var request bindingRequest
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil {
		t.Fatal(err)
	}
	directory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{}
	client.protectLocalOperator(request.Broker, func(ctx context.Context, op SecurityRequest) (SecurityResponse, error) {
		return callSecurityAt(ctx, directory, op)
	})
	if err := AuthorizeForwarding(t.Context(), client, request.Job, request.Selection, request.Scope, 0, true, nil); err != nil {
		t.Fatal(err)
	}
}

func TestBindingLeaseFixedExpiry(t *testing.T) {
	f := newBindingFixture(t, syntheticTerminal())
	a := f.broker.security
	start := time.Now()
	var elapsed atomic.Int64
	a.mutex.Lock()
	a.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	a.mutex.Unlock()

	if err := f.authorize(t.Context(), 10*time.Second, false); err != nil {
		t.Fatal(err)
	}
	for index, id := range []string{"first", "second", "third"} {
		if index != 0 {
			elapsed.Store(int64(index) * int64(4*time.Second))
			f.job.ID = id
			input, err := json.Marshal(bindingRequest{
				Broker: f.config.BrokerKey, Job: f.job, Selection: f.selection, Scope: Hash("synthetic-project-and-provider"),
			})
			if err != nil {
				t.Fatal(err)
			}
			command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBindingReuseClient$")
			command.Dir = f.directory
			command.Env = []string{"DOCKPIPE_TEST_REUSE_CLIENT=1"}
			command.Stdin = bytes.NewReader(input)
			if output, err := command.CombinedOutput(); err != nil || bytes.Contains(output, []byte(f.value)) {
				t.Fatal("independent reuse failed or disclosed values", err)
			}
		}

		job := f.assign(t)
		values, err := receiveBindings(t.Context(), f.worker, job)
		if err != nil || len(values) != 1 || values["TOKEN"] != f.value {
			t.Fatal("encrypted delivery mismatch", err)
		}
		if _, err := receiveBindings(t.Context(), f.worker, job); err == nil {
			t.Fatal("replayed claim")
		}
		f.complete(t, job, contract.Result{Status: "success", ExitCode: 0})
	}

	elapsed.Store(int64(10 * time.Second))
	f.job.ID = "expired"
	if f.authorize(t.Context(), 0, true) == nil || f.resolutions != 1 {
		t.Fatal("lease renewed or resolver repeated")
	}
}

func TestBindingHandoffIsolation(t *testing.T) {
	f := newBindingFixture(t, syntheticTerminal())
	if err := f.authorize(t.Context(), 0, false); err != nil {
		t.Fatal(err)
	}
	transport := f.worker.HTTP.Transport
	f.worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		response, err := transport.RoundTrip(request)
		if err != nil || request.URL.Path != bindingPath {
			return response, err
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		var ciphertext []byte
		if err != nil || json.Unmarshal(data, &ciphertext) != nil || bytes.Contains(ciphertext, []byte(f.value)) {
			t.Fatal("worker transfer was not opaque")
		}
		response.Body = io.NopCloser(bytes.NewReader(data))
		return response, nil
	})
	job := f.assign(t)
	result := executeBindingDelivery(t.Context(), f.worker, f.root, "", f.config, "instance", job)
	if result.Status != "success" || result.Log != "" || len(result.Artifacts) != 0 {
		t.Fatal("scoped terminal did not complete privately", result.Status)
	}
	f.complete(t, job, result)
	f.job.ID = "later"
	if f.authorize(t.Context(), 0, true) == nil {
		t.Fatal("per-run approval was reusable")
	}

	for _, directory := range []string{f.directory, filepath.Dir(f.broker.path), f.root} {
		err := filepath.WalkDir(directory, func(path string, item os.DirEntry, err error) error {
			if err != nil || !item.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if bytes.Contains(data, []byte(f.value)) {
				t.Fatal("binding persisted")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(f.broker.state)
	if err != nil || bytes.Contains(data, []byte(f.value)) {
		t.Fatal("binding entered broker state")
	}
}

func TestBindingLeaseRevocation(t *testing.T) {
	for _, action := range []string{"revoke-forward", "lock", "screen-lock", "restart"} {
		t.Run(action, func(t *testing.T) {
			f := newBindingFixture(t, syntheticTerminal())
			if err := f.authorize(t.Context(), time.Minute, false); err != nil {
				t.Fatal(err)
			}
			job := f.assign(t)
			authority := f.broker.security
			authority.mutex.Lock()
			retained := authority.forward.payload
			authority.mutex.Unlock()

			switch action {
			case "screen-lock":
				f.platform.mutex.Lock()
				f.platform.snapshot.Locked = true
				f.platform.mutex.Unlock()
				authority.Sample(t.Context())
				f.platform.mutex.Lock()
				f.platform.snapshot.Locked = false
				f.platform.mutex.Unlock()
			case "restart":
				f.stop()
				if f.authorize(t.Context(), 0, true) == nil {
					t.Fatal("reuse succeeded without the broker")
				}
				stop, err := f.broker.startOperatorSecurityAt(t.Context(), f.platform, f.directory)
				if err != nil {
					t.Fatal(err)
				}
				defer stop()
			default:
				if _, err := f.sender.securityCall(t.Context(), SecurityRequest{Action: action}); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(retained, make([]byte, len(retained))) {
				t.Fatal("revoked payload retained")
			}
			if _, err := f.sender.securityCall(t.Context(), SecurityRequest{Action: "unlock"}); err != nil {
				t.Fatal(err)
			}
			if _, err := receiveBindings(t.Context(), f.worker, job); err == nil {
				t.Fatal("revoked handoff survived unlock")
			}
			f.job.ID = "later"
			if f.authorize(t.Context(), 0, true) == nil || f.resolutions != 1 {
				t.Fatal("revoked lease was restored")
			}
		})
	}
}

func TestBindingLeaseRequiresBothApprovals(t *testing.T) {
	t.Run("native denial", func(t *testing.T) {
		f := newBindingFixture(t, syntheticTerminal())
		f.platform.mutex.Lock()
		f.platform.authError = context.Canceled
		f.platform.mutex.Unlock()

		if f.authorize(t.Context(), time.Minute, false) == nil || f.resolutions != 0 {
			t.Fatal("denied local approval reached the resolver")
		}
	})

	t.Run("worker without binding support", func(t *testing.T) {
		f := newBindingFixture(t, syntheticTerminal())
		f.broker.mutex.Lock()
		catalog := f.broker.features.catalogs[f.job.Node]
		f.broker.mutex.Unlock()

		catalog.BindingGrants = nil
		if err := f.worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
			t.Fatal(err)
		}

		if f.authorize(t.Context(), time.Minute, false) == nil || f.resolutions != 0 {
			t.Fatal("worker without a grant reached the resolver")
		}
	})
}

func TestBindingLeaseScopeAndConsent(t *testing.T) {
	f := newBindingFixture(t, syntheticTerminal())
	job := f.job
	f.job.BindingGrant = Hash("other")
	if f.authorize(t.Context(), time.Minute, false) == nil || f.resolutions != 0 {
		t.Fatal("missing grant invoked provider")
	}
	f.job = job
	f.job.Target.Generation = Hash("stale")
	if f.authorize(t.Context(), time.Minute, false) == nil || f.resolutions != 0 {
		t.Fatal("stale target invoked provider")
	}
	f.job = job
	if err := f.authorize(t.Context(), time.Minute, false); err != nil {
		t.Fatal(err)
	}
	assigned := f.assign(t)
	if _, err := receiveBindings(t.Context(), f.worker, assigned); err != nil {
		t.Fatal(err)
	}
	if f.authorize(t.Context(), 0, true) == nil {
		t.Fatal("already assigned job reused")
	}

	job.ID = "changed"
	err := AuthorizeForwarding(t.Context(), f.sender, job, f.selection, Hash("different-project"), 0, true, nil)
	if err == nil {
		t.Fatal("changed sender scope accepted")
	}
	f.job = job
	f.selection.Bindings = []string{"OTHER"}
	if f.authorize(t.Context(), 0, true) == nil {
		t.Fatal("changed selection accepted")
	}
}

// Run against an explicitly supplied candidate CLI so the worker really
// launches a separate Dockpipe process. Only the opt-in installed variant
// contacts a provider, using a disposable, non-sensitive qualification field.
func TestBindingWorkflowCandidate(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_BINDING_CLI")
	if !filepath.IsAbs(executable) {
		t.Skip("set DOCKPIPE_TEST_BINDING_CLI to the absolute candidate executable")
	}
	project := os.Getenv("DOCKPIPE_TEST_BINDING_PROJECT")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	sources := []string{"yaml", "cli", "desktop"}
	if os.Getenv("DOCKPIPE_TEST_BINDING_COMPOSE") == "1" {
		sources = append(sources, "compose")
	}

	if filepath.IsAbs(project) {
		sources = append(sources, "installed")
	}

	for _, source := range sources {
		t.Run(source, func(t *testing.T) {
			if source != "installed" {
				t.Setenv("HOME", t.TempDir())
			}

			config := "name: demo\nvault: environment\ndocker_preflight: false\n"
			if source != "cli" {
				config += "forward_secrets: {environment: development, bindings: [TOKEN]}\n"
			}
			config += "steps:\n  - kind: host\n    run: verify.sh\n"
			script := `#!/bin/sh
set -eu
test "${#TOKEN}" = 64
test -z "${OTHER:-}"
printf '%s' "$TOKEN"
printf '%s' "$TOKEN" >&2
`
			bundle := contract.Bundle{
				WorkflowFile: "config.yml",
				Files: []contract.BundleFile{
					{Path: "config.yml", Data: []byte(config)},
					{Path: "verify.sh", Data: []byte(script), Executable: true},
				},
			}
			if source == "installed" {
				bundle.Files[1].Data = []byte("#!/bin/sh\nset -eu\ntest -n \"$TOKEN\"\n")
			}
			if source == "compose" {
				// Validate interpolation only. No daemon, service or persisted model.
				bundle.Files[1].Data = []byte("#!/bin/sh\nset -eu\ndocker compose -p fixture -f compose.yaml config --quiet\n")
				bundle.Files = append(bundle.Files, contract.BundleFile{
					Path: "compose.yaml",
					Data: []byte("services:\n  check:\n    image: fixture\n    environment:\n      CHECK: ${TOKEN:?missing}\n"),
				})
			}

			f := newBindingFixture(t, bundle)
			timeout := 15 * time.Second
			if source == "installed" {
				timeout = 2 * time.Minute
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			done := make(chan error, 1)
			go func() { done <- RunWorkflowWorker(ctx, f.root, executable, f.config) }()
			defer func() {
				cancel()
				<-done
			}()

			for {
				catalogs, err := f.sender.FeatureCatalog(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if len(catalogs) == 1 && catalogs[0].WorkflowOnly {
					f.job.Target = catalogs[0].Target
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			var approvalError error
			switch source {
			case "installed":
				approvalError = f.authorizeDesktopFixture(ctx, project)
			case "desktop", "compose":
				approvalError = f.authorizeDesktopFixture(ctx, "")
			default:
				approvalError = f.authorize(ctx, 0, false)
			}
			if approvalError != nil {
				t.Fatal(approvalError)
			}

			request := contract.SubmitRequest{Submission: f.job, Bundle: &f.bundle}
			if err := f.sender.Call(ctx, "/v1/submit", request, nil); err != nil {
				t.Fatal(err)
			}
			var job contract.Job
			for job.Result == nil {
				time.Sleep(100 * time.Millisecond)
				if err := f.sender.Call(ctx, "/v1/job", map[string]string{"id": f.job.ID}, &job); err != nil {
					t.Fatal(err)
				}
			}
			if job.Status != "success" || job.Result.Log != "" || len(job.Result.Artifacts) != 0 {
				t.Fatalf("workflow execution failed or disclosed output, status %s, exit %d", job.Status, job.Result.ExitCode)
			}
		})
	}
}

func TestBindingLeaseRechecksApproval(t *testing.T) {
	for _, event := range []string{"worker restart", "screen lock"} {
		t.Run(event, func(t *testing.T) {
			f := newBindingFixture(t, syntheticTerminal())
			authority := f.broker.security
			authority.mutex.Lock()
			authority.policy.LockOnScreenLock = false
			authority.mutex.Unlock()

			f.platform.mutex.Lock()
			f.platform.authenticate = func(ctx context.Context) error {
				if event == "worker restart" {
					f.broker.mutex.Lock()
					delete(f.broker.features.catalogs, f.job.Node)
					f.broker.mutex.Unlock()
					return nil
				}

				for _, locked := range []bool{true, false} {
					f.platform.mutex.Lock()
					f.platform.snapshot.Locked = locked
					f.platform.mutex.Unlock()
					authority.Sample(ctx)
				}
				return nil
			}
			f.platform.mutex.Unlock()

			if f.authorize(t.Context(), time.Minute, false) == nil || f.resolutions != 0 {
				t.Fatal("invalidated approval reached the resolver")
			}
			if event == "screen lock" {
				f.platform.mutex.Lock()
				f.platform.authenticate = nil
				f.platform.mutex.Unlock()
				if err := f.authorize(t.Context(), time.Minute, false); err != nil {
					t.Fatal("fresh approval unavailable after unlock", err)
				}
			}
		})
	}
}

func TestBindingLeaseCancellationAndRetry(t *testing.T) {
	f := newBindingFixture(t, syntheticTerminal())
	if err := f.authorize(t.Context(), time.Minute, false); err != nil {
		t.Fatal(err)
	}
	request := contract.SubmitRequest{Submission: f.job, Bundle: &f.bundle}
	if err := f.sender.Call(t.Context(), "/v1/submit", request, nil); err != nil {
		t.Fatal(err)
	}
	cancel := contract.JobCancelRequest{ID: f.job.ID, Submission: &f.job}
	if err := f.sender.Call(t.Context(), "/v1/cancel", cancel, nil); err != nil {
		t.Fatal(err)
	}

	f.job.ID = "replacement"
	if err := f.authorize(t.Context(), 0, true); err != nil || f.resolutions != 1 {
		t.Fatal("cancelled job blocked reuse", err)
	}
	job := f.assign(t)
	if _, err := receiveBindings(t.Context(), f.worker, job); err != nil {
		t.Fatal(err)
	}

	request.Submission = f.job
	var existing contract.Job
	if err := f.sender.Call(t.Context(), "/v1/submit", request, &existing); err != nil || existing.Submission != job.Submission || existing.Status != "running" {
		t.Fatal("same submission was not reconciled after claim", err)
	}
	request.BindingGrant = Hash("different")
	if f.sender.Call(t.Context(), "/v1/submit", request, nil) == nil {
		t.Fatal("changed grant reused the same job ID")
	}
	if _, err := receiveBindings(t.Context(), f.worker, job); err == nil {
		t.Fatal("submission retry restored a consumed handoff")
	}
}

func TestBindingCatalogFallbackRetainsWorkflowGrants(t *testing.T) {
	broker, _, worker, _, _, _, catalog := featureFixture(t)
	catalog.WorkflowDelivery = true
	catalog.WorkflowProfiles = []string{"demo"}
	// Force a signed rejection of only the new field, like a strict older broker.
	catalog.BindingGrants = []string{"invalid"}
	if err := publishFeatureCatalog(t.Context(), worker, catalog, nil); err != nil {
		t.Fatal(err)
	}

	broker.mutex.Lock()
	stored := broker.features.catalogs[catalog.Target.Node]
	broker.mutex.Unlock()
	if !stored.WorkflowDelivery || len(stored.WorkflowProfiles) != 1 || stored.WorkflowProfiles[0] != "demo" || len(stored.BindingGrants) != 0 {
		t.Fatal("catalog fallback dropped an existing workflow grant")
	}
}

func TestBindingHandoffRechecksEnrollmentAfterSample(t *testing.T) {
	f := newBindingFixture(t, syntheticTerminal())
	if err := f.authorize(t.Context(), 0, false); err != nil {
		t.Fatal(err)
	}
	job := f.assign(t)

	// Simulate concurrent revocation during the HTTP claim's native query.
	// Background samples have no HTTP server in their context.
	var revoked atomic.Bool
	f.platform.mutex.Lock()
	f.platform.beforeSample = func(ctx context.Context) {
		if ctx.Value(http.ServerContextKey) == nil || !f.broker.mutex.TryLock() {
			return
		}
		defer f.broker.mutex.Unlock()
		enrollment := f.broker.state.Nodes[job.Node]
		enrollment.Revoked = true
		f.broker.state.Nodes[job.Node] = enrollment
		revoked.Store(true)
	}
	f.platform.mutex.Unlock()

	if _, err := receiveBindings(t.Context(), f.worker, job); err == nil || !revoked.Load() {
		t.Fatal("claim blocked concurrent revocation or released a handoff after revocation")
	}
}

func TestBindingLeaseFailureBeforeClaimReleasesHandoff(t *testing.T) {
	f := newBindingFixture(t, syntheticTerminal())
	if err := f.authorize(t.Context(), time.Minute, false); err != nil {
		t.Fatal(err)
	}
	job := f.assign(t)
	f.complete(t, job, contract.Result{Status: "failure", ExitCode: -1})

	f.job.ID = "retry-after-failure"
	if err := f.authorize(t.Context(), 0, true); err != nil || f.resolutions != 1 {
		t.Fatal("terminal failure left a handoff pending", err)
	}
}
