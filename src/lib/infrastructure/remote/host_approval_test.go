//go:build linux

package remote

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

func TestHostPermissionGuidance(t *testing.T) {
	for platform, permissions := range map[string][]string{
		"darwin":  {"macos-screen", "macos-files", "macos-automation", "macos-accessibility"},
		"windows": {"windows-uac"},
	} {
		for _, permission := range permissions {
			instructions, local := hostInstructions(platform, permission)
			if instructions == "" || !local {
				t.Fatal(permission)
			}
			if instructions, _ := hostInstructions("linux", permission); instructions != "" {
				t.Fatal("cross-platform permission accepted")
			}
		}
	}
}

func TestHostApprovalNetworkRace(t *testing.T) {
	f := desktopBindingFixture(t)
	first := f.namedReviewClient(t, "first")
	second := f.namedReviewClient(t, "second")
	unrelated := f.namedReviewClient(t, "other")
	var calls atomic.Int32
	policy := DesktopForwarding{
		Approver: "network",
		StepUp: func(context.Context) error {
			calls.Add(1)
			return nil
		},
	}
	broker := f.broker
	broker.mutex.Lock()
	broker.push = &approvalPushConfig{APNSTopic: "org.example.fixture"}
	broker.mutex.Unlock()
	for _, client := range []*Client{first, unrelated} {
		registration := PushRegistration{Provider: "apns", Token: Hash(client.Identity.PublicKey)}
		if err := client.Call(t.Context(), ApprovalPushPath, registration, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := broker.EnableHostApprovals(f.job.Node, policy); err != nil {
		t.Fatal(err)
	}
	broker.mutex.Lock()
	for i := 0; i < 2; i++ {
		broker.state.AccessPolicy.Rules[i].Grants = []contract.AccessGrant{{Feature: "approvals.host", Profiles: []string{"pam"}}}
	}
	err := broker.state.AccessPolicy.Validate()
	broker.mutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := f.sender.securityCall(ctx, SecurityRequest{Action: "host-approval", Permission: "pam"})
		done <- err
	}()
	for {
		if _, err := first.ApprovalInbox(ctx); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatal("early result", err)
		case <-ctx.Done():
			t.Fatal("missing notification")
		case <-time.After(10 * time.Millisecond):
		}
	}
	registration, hint, ok := broker.nextPush()
	if !ok || registration.Token != Hash(first.Identity.PublicKey) || hint.Digest == "" {
		t.Fatal("wrong notification recipient")
	}
	if _, _, ok := broker.nextPush(); ok {
		t.Fatal("duplicate or unrelated push")
	}
	if _, err := unrelated.ApprovalInbox(ctx); err == nil {
		t.Fatal("unrelated session received a notification")
	}
	a, err := first.ReadBindingReview(ctx)
	if err != nil || a.Host == nil || a.Host.Permission != "pam" || a.Host.PID <= 0 {
		t.Fatal("missing authenticated host details", err)
	}
	b, err := second.ReadBindingReview(ctx)
	if err != nil || b.Digest() == a.Digest() {
		t.Fatal("missing device binding", err)
	}

	decide := func(client *Client, review BindingReview) error {
		return client.Call(ctx, BindingDecisionPath, BindingDecision{Digest: review.Digest(), Decision: "approve"}, nil)
	}
	if decide(second, a) == nil {
		t.Fatal("cross-device decision accepted")
	}
	results := make(chan error, 2)
	go func() { results <- decide(first, a) }()
	go func() { results <- decide(second, b) }()
	one, two := <-results, <-results
	if (one == nil) == (two == nil) {
		t.Fatal("expected one winner", one, two)
	}
	if err := <-done; err != nil || calls.Load() != 1 {
		t.Fatal("expected exactly one PAM check", err)
	}
	if _, err := second.ApprovalInbox(ctx); err == nil {
		t.Fatal("completed request still visible")
	}
}
