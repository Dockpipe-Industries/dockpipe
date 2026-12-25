//go:build linux || darwin

package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	secretio "dockpipe/src/lib/infrastructure/secretenv"
)

func desktopBindingFixture(t *testing.T) *bindingFixture {
	t.Helper()
	return newBindingFixture(t, contract.Bundle{
		WorkflowFile: "config.yml",
		Files: []contract.BundleFile{
			{Path: "config.yml", Data: []byte("vault: environment\nforward_secrets: {environment: development, bindings: [TOKEN]}\n")},
		},
	})
}

func TestDesktopForwardOneUse(t *testing.T) {
	f := desktopBindingFixture(t)
	scope := Hash("reviewed")
	request := bindingRequest{Broker: f.sender.BrokerKey, Job: f.job, Selection: f.selection, Scope: scope}
	call := func(request bindingRequest) (SecurityResponse, error) {
		return f.sender.securityCall(t.Context(), SecurityRequest{Action: "forward-desktop", Forward: &request})
	}
	if _, err := call(request); err == nil {
		t.Fatal("desktop resolution enabled by default")
	}

	var reviews atomic.Int32
	err := f.broker.security.EnableDesktopForwarding(DesktopForwarding{
		Scope: scope,
		Review: func(job contract.Submission, selection secretenv.Selection) (DesktopResolution, error) {
			reviews.Add(1)
			return func(context.Context) (map[string]string, error) {
				return map[string]string{"TOKEN": f.value}, nil
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, mutate := range []func(*bindingRequest){
		func(r *bindingRequest) { r.Seconds = 30 },
		func(r *bindingRequest) { r.Scope = Hash("other") },
		func(r *bindingRequest) { r.Reuse = true },
		func(r *bindingRequest) { r.Ticket = "caller" },
		func(r *bindingRequest) { r.Values = map[string]string{"TOKEN": "caller"} },
		func(r *bindingRequest) { r.Selection.Bindings = []string{"OTHER"} },
		func(r *bindingRequest) { r.Job.Root = "terminal" },
	} {
		invalid := request
		mutate(&invalid)
		if _, err := call(invalid); err == nil || reviews.Load() != 0 {
			t.Fatal("unapproved input reached desktop review")
		}
	}

	response, err := call(request)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(response)
	if err != nil || response.Ticket != "" || bytes.Contains(data, []byte(f.value)) || reviews.Load() != 1 {
		t.Fatal("unexpected broker response")
	}

	job := f.assign(t)
	values, err := receiveBindings(t.Context(), f.worker, job)
	if err != nil || len(values) != 1 || values["TOKEN"] != f.value {
		t.Fatal("worker handoff failed", err)
	}
	if _, err := receiveBindings(t.Context(), f.worker, job); err == nil {
		t.Fatal("worker replay accepted")
	}
}

func TestDesktopForwardFailure(t *testing.T) {
	for _, reason := range []string{"provider", "revoked", "locked", "cancelled", "oversized"} {
		t.Run(reason, func(t *testing.T) {
			f := desktopBindingFixture(t)
			scope := Hash("reviewed")
			authority := f.broker.security
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var invoked atomic.Bool
			err := authority.EnableDesktopForwarding(DesktopForwarding{
				Scope: scope,
				Review: func(contract.Submission, secretenv.Selection) (DesktopResolution, error) {
					return func(context.Context) (map[string]string, error) {
						invoked.Store(true)
						switch reason {
						case "oversized":
							return map[string]string{"TOKEN": strings.Repeat("x", securityIPCBytes)}, nil
						case "provider":
							return nil, errors.New(f.value)
						case "revoked":
							if _, err := f.sender.securityCall(ctx, SecurityRequest{Action: "revoke-forward"}); err != nil {
								t.Error(err)
							}
						case "locked":
							authority.Lock()
						case "cancelled":
							cancel()
						}
						return map[string]string{"TOKEN": f.value}, nil
					}, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}

			request := bindingRequest{Broker: f.sender.BrokerKey, Job: f.job, Selection: f.selection, Scope: scope}
			err = authority.forwardFromDesktop(ctx, 0, request)
			if !invoked.Load() || !errors.Is(err, errBindingDenied) {
				t.Fatal("resolution failure was not sanitized or did not reach provider")
			}
			authority.mutex.Lock()
			defer authority.mutex.Unlock()
			if authority.forward != nil {
				t.Fatal("pending binding survived failure")
			}
		})
	}
}

func (f *bindingFixture) authorizeDesktopFixture(ctx context.Context, project string) error {
	scope := Hash("synthetic desktop")
	expected := f.job
	err := f.broker.security.EnableDesktopForwarding(DesktopForwarding{
		Scope: scope,
		Review: func(job contract.Submission, selection secretenv.Selection) (DesktopResolution, error) {
			if job != expected || BindingGrant(job, selection) != expected.BindingGrant {
				return nil, errBindingDenied
			}

			return func(ctx context.Context) (map[string]string, error) {
				if project != "" {
					return resolveQualificationField(ctx, project)
				}
				return map[string]string{"TOKEN": f.value}, nil
			}, nil
		},
	})
	if err != nil {
		return err
	}

	return RequestDesktopForwarding(ctx, f.sender, f.job, f.selection, scope)
}

func TestDesktopForwardLocalTarget(t *testing.T) {
	f := desktopBindingFixture(t)
	authority := f.broker.security
	scope := Hash("local")
	var resolutions atomic.Int32
	policy := DesktopForwarding{
		Scope: scope, Local: true,
		Review: func(contract.Submission, secretenv.Selection) (DesktopResolution, error) {
			return func(context.Context) (map[string]string, error) {
				resolutions.Add(1)
				return map[string]string{"TOKEN": f.value}, nil
			}, nil
		},
	}
	if err := authority.EnableDesktopForwarding(policy); err != nil {
		t.Fatal(err)
	}

	request := func() error {
		return RequestDesktopForwarding(t.Context(), f.sender, f.job, f.selection, scope)
	}
	if request() == nil || resolutions.Load() != 0 {
		t.Fatal("ordinary worker admitted to local mode")
	}

	// Simulate a dedicated worker's signed catalog without creating OS users.
	owner := authority.owner.id
	if owner == "0" {
		t.Skip("local mode denies a root broker")
	}
	catalog := contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: f.job.Target, WorkflowOnly: true}
	f.config.LocalBindingOwner = owner
	f.config.Profiles = nil
	advertiseWorkflowGrants(&catalog, f.config)
	if err := f.worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	if err := request(); err != nil || resolutions.Load() != 1 {
		t.Fatal("dedicated worker rejected", err)
	}

	job := f.assign(t)
	catalog.LocalBindingAudience = Hash("different operator")
	if err := f.worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := receiveBindings(t.Context(), f.worker, job); err == nil {
		t.Fatal("changed worker audience received a handoff")
	}
}

func resolveQualificationField(ctx context.Context, project string) (map[string]string, error) {
	config, err := domain.LoadDockpipeProjectConfig(project)
	if err != nil || config == nil {
		return nil, errBindingDenied
	}
	environment, ok := config.Secrets.Environments["qualification"]
	if !ok || len(environment.Bindings) != 1 || environment.Bindings["CHECK_FIELD"] == "" {
		return nil, errBindingDenied
	}

	request := secretenv.Request{
		Schema:     secretenv.Schema,
		Parameters: environment.Parameters,
		Bindings:   map[string]string{"TOKEN": environment.Bindings["CHECK_FIELD"]},
	}
	return secretio.Resolve(ctx, project, environment.Resolver, request)
}
