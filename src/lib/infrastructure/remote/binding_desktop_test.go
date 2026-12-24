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

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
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

func (f *bindingFixture) authorizeDesktopFixture(ctx context.Context) error {
	scope := Hash("synthetic desktop")
	expected := f.job
	err := f.broker.security.EnableDesktopForwarding(DesktopForwarding{
		Scope: scope,
		Review: func(job contract.Submission, selection secretenv.Selection) (DesktopResolution, error) {
			if job != expected || BindingGrant(job, selection) != expected.BindingGrant {
				return nil, errBindingDenied
			}

			return func(context.Context) (map[string]string, error) {
				return map[string]string{"TOKEN": f.value}, nil
			}, nil
		},
	})
	if err != nil {
		return err
	}

	return RequestDesktopForwarding(ctx, f.sender, f.job, f.selection, scope)
}
