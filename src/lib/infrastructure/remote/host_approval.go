package remote

import (
	"context"
	"errors"
	"runtime"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/infrastructure/telemetry"
)

// The IPC peer selects an operation, never display text, a PAM service,
// an executable or an account. Only local OS checks can grant OS rights.
type HostApproval struct {
	Requester    string                    `json:"requester"`
	Host         contract.ConnectionMember `json:"host"`
	PID          int                       `json:"pid"`
	Permission   string                    `json:"permission"`
	Instructions string                    `json:"instructions"`
	LocalOnly    bool                      `json:"local_only"`
}

func hostInstructions(platform, permission string) (string, bool) {
	switch platform + "/" + permission {
	case "linux/pam-user":
		return "Authenticate once for the signed-in user's dockpipe-user PAM service. This decision replaces local verification for this request only. No system login or elevation.", false
	case "linux/dockpipe-auth", "darwin/dockpipe-auth", "windows/dockpipe-auth":
		return "Authenticate once for Dockpipe on this host instead of local verification. This does not unlock the host or grant system permissions.", false
	case "linux/pam":
		return "Approve one dockpipe-forward PAM check. The host must still complete its configured PAM stack.", false
	case "linux/polkit":
		return "Approve one Dockpipe authentication check. Complete the polkit prompt on this machine.", false
	case "darwin/macos-auth":
		return "Approve one Dockpipe authentication check. Complete the macOS authentication prompt on this Mac.", false
	case "windows/windows-hello":
		return "Approve one Dockpipe authentication check. Complete Windows Hello on this PC.", false
	case "windows/windows-uac":
		return "On this PC, verify the app and publisher in the UAC prompt. Choose Yes or No there for this operation.", true
	case "darwin/macos-accessibility":
		return "On this Mac, open System Settings → Privacy & Security → Accessibility. Verify the requesting app before enabling access, then retry.", true
	case "darwin/macos-screen":
		return "On this Mac, open System Settings → Privacy & Security → Screen & System Audio Recording. Verify the app and restart it if prompted.", true
	case "darwin/macos-automation":
		return "On this Mac, open System Settings → Privacy & Security → Automation. Check the requesting app and the app it wants to control, then retry.", true
	case "darwin/macos-files":
		return "On this Mac, review the requesting app in System Settings → Privacy & Security → Full Disk Access. Enable only if necessary, then reopen the app.", true
	}
	return "", true
}

func (b *Broker) EnableHostApprovals(node string, policy DesktopForwarding) error {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	a := b.security
	if a == nil || !contract.ValidID(node) || policy.Review != nil || policy.Local {
		return errAccessDenied
	}
	if policy.LocalPromptOnDemand && !policy.TrustedPhoneAuth {
		return errAccessDenied
	}
	if policy.TrustedPhoneAuth && (policy.AllowNetwork || policy.StepUp != nil || !policy.Enroll && policy.BiometricKey == "") {
		return errAccessDenied
	}

	if policy.Enroll {
		if policy.Approver != "" || policy.BiometricKey != "" {
			return errAccessDenied
		}
	} else if policy.AllowNetwork || policy.Approver != "network" && !validMachineNonce(policy.Approver) {
		return errAccessDenied
	}
	if policy.BiometricKey != "" && (policy.Approver == "network" || !validMachineNonce(policy.BiometricKey)) {
		return errAccessDenied
	}
	enrollment, ok := b.state.Nodes[node]
	if !ok || enrollment.MachineKey == "" {
		return errAccessDenied
	}
	host := contract.ConnectionMember{Node: node, Fingerprint: remoteidentity.Fingerprint(enrollment.MachineKey)}
	if !b.accessEnrollment(host) {
		return errAccessDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.approvalHost.Node != "" || a.desktopForward.Review != nil {
		return errAccessDenied
	}
	a.approvalHost = host
	policy.Scope = Hash("dockpipe.host-approval/v1:" + node + ":" + host.Fingerprint)
	a.desktopForward = policy
	if policy.Enroll {
		a.enrollmentReady = make(chan struct{}, 1)
	}
	return nil
}

func (a *SecurityAuthority) beginHostReview(pid int, requester, permission string) (*bindingReviewState, DesktopForwarding, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	policy := a.desktopForward
	instructions, local := hostInstructions(runtime.GOOS, permission)
	if alternativeAuth(permission) && (!policy.TrustedPhoneAuth || policy.BiometricKey == "" || policy.AllowNetwork || policy.StepUp != nil) {
		return nil, policy, errAccessDenied
	}

	if pid <= 0 || a.approvalHost.Node == "" || a.hostReview != nil || policy.Enroll || policy.Approver == "" ||
		instructions == "" || permission == "pam" && policy.StepUp == nil ||
		a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked {
		return nil, policy, errAccessDenied
	}

	nonce, err := Secret()
	if err != nil {
		return nil, policy, errAccessDenied
	}
	state := &bindingReviewState{
		review: BindingReview{
			Host: &HostApproval{
				Host:         a.approvalHost,
				PID:          pid,
				Requester:    requester,
				Permission:   permission,
				Instructions: instructions,
				LocalOnly:    local,
			},
			Broker: remoteidentity.Fingerprint(a.audience), BrokerPlatform: runtime.GOOS,
			Device: policy.Approver, BiometricKey: policy.BiometricKey,
			Scope: policy.Scope, Nonce: nonce, Expires: a.now().UTC().Add(90 * time.Second),
		},
		delegated:    policy.Approver == "network",
		allowNetwork: policy.AllowNetwork,
		readers:      make(map[string]bool), done: make(chan struct{}),
	}
	if policy.BiometricKey != "" && !local {
		state.biometric, err = contract.NewPendingMobileApproval(state.review.biometricRequest())
		if err != nil {
			return nil, policy, errAccessDenied
		}
	}

	a.hostReview = state
	return state, policy, nil
}

func (a *SecurityAuthority) requestHostApproval(ctx context.Context, pid int, permission string) error {
	collector := telemetry.NativeCollector{}
	peer, err := collector.Inspect(ctx, pid)
	if err != nil {
		return errAccessDenied
	}
	requester := peer.Name
	if !contract.ValidID(requester) {
		requester = "local-client"
	}
	state, policy, err := a.beginHostReview(pid, requester, permission)
	if err != nil {
		return err
	}
	defer func() {
		a.mutex.Lock()
		state.finish(false)
		if a.hostReview == state {
			a.hostReview = nil
		}
		a.mutex.Unlock()
	}()

	ctx, cancel := context.WithDeadline(ctx, state.review.Expires)
	defer cancel()

	if alternativeAuth(permission) && policy.TrustedPhoneAuth && !policy.LocalPromptOnDemand {
		stopPrompt := a.startLocalPrompt(ctx, pid, state)
		defer stopPrompt()
	}

	select {
	case <-ctx.Done():
		return errAccessDenied
	case <-state.done:
	}
	if state.review.Host.LocalOnly {
		return errors.New("complete this permission on the requesting machine")
	}
	if ctx.Err() != nil || !state.approved || !a.checkReviewer(state) {
		return errAccessDenied
	}

	current, err := collector.Inspect(ctx, pid)
	if err != nil || !telemetry.SameProcess(peer.ProcessIdentity, current.ProcessIdentity) || peer.Name != current.Name {
		return errAccessDenied
	}

	if alternativeAuth(permission) {
		// This is a separate application authentication contract. Existing
		// platform checks and mandatory step-up never enter this branch.
		if state.delegated || state.biometric == nil || !policy.TrustedPhoneAuth {
			return errAccessDenied
		}
	} else if permission == "pam" {
		if policy.StepUp(ctx) != nil {
			return errAccessDenied
		}
	} else {
		_, release, err := a.authenticate(ctx, pid)
		if err != nil {
			return errAccessDenied
		}
		defer release()
	}

	current, err = collector.Inspect(ctx, pid)
	if err != nil || !telemetry.SameProcess(peer.ProcessIdentity, current.ProcessIdentity) || peer.Name != current.Name || !a.checkReviewer(state) {
		return errAccessDenied
	}
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if ctx.Err() != nil || !a.now().Before(state.review.Expires) || a.hostReview != state || a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked {
		return errAccessDenied
	}
	return nil
}
