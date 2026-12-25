package remote

import (
	"context"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
)

// DesktopForwarding is installed by the foreground broker owner only.
// Review checks local configuration without running a provider. Its result
// stays inside the broker and runs only after fresh OS authentication.
type DesktopForwarding struct {
	TrustedPhoneAuth    bool
	LocalPromptOnDemand bool
	PushConfig          string
	AllowNetwork        bool
	ApprovalHost        string
	Enroll              bool
	BiometricKey        string
	Local               bool
	Approver            string
	StepUp              func(context.Context) error
	Scope               string
	Review              func(contract.Submission, secretenv.Selection) (DesktopResolution, error)
}

type DesktopResolution func(context.Context) (map[string]string, error)

func (a *SecurityAuthority) EnableDesktopForwarding(policy DesktopForwarding) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	if policy.TrustedPhoneAuth || policy.LocalPromptOnDemand || policy.AllowNetwork && !policy.Enroll {
		return errBindingDenied
	}
	if !policy.Enroll && (policy.StepUp != nil || policy.BiometricKey != "") && policy.Approver == "" {
		return errBindingDenied
	}
	if policy.BiometricKey != "" && (policy.Approver == "network" || !validMachineNonce(policy.BiometricKey)) {
		return errBindingDenied
	}
	if (policy.Enroll || policy.Approver != "") && a.checkReviewer == nil {
		return errBindingDenied
	}
	if a.approvalHost.Node != "" || policy.Review == nil || policy.Scope == "" || a.desktopForward.Review != nil {
		return errBindingDenied
	}

	if policy.Enroll {
		if policy.Approver != "" || policy.BiometricKey != "" || !validMachineNonce(policy.Scope) {
			return errBindingDenied
		}
		a.enrollmentReady = make(chan struct{}, 1)
	}
	a.desktopForward = policy
	return nil
}

// RequestDesktopForwarding sends only the operation and binding names.
// There is no fallback to invoking a provider in the submitting process.
func RequestDesktopForwarding(ctx context.Context, client *Client, job contract.Submission, selection secretenv.Selection, scope string) error {
	if client.securityCall == nil {
		return errBindingDenied
	}

	_, err := client.securityCall(ctx, SecurityRequest{
		Action: "forward-desktop",
		Forward: &bindingRequest{
			Broker: client.BrokerKey, Job: job, Selection: selection, Scope: scope,
		},
	})
	return err
}

func (a *SecurityAuthority) forwardFromDesktop(ctx context.Context, pid int, request bindingRequest) error {
	defer clear(request.Values)
	a.mutex.Lock()
	policy := a.desktopForward
	a.mutex.Unlock()

	if policy.Enroll || policy.Review == nil || policy.Scope != request.Scope || request.Broker != a.audience ||
		request.Values != nil || request.Ticket != "" || request.Reuse || request.Seconds != 0 ||
		request.Job.Root != "" || request.Job.Validate() != nil || request.Job.BindingGrant == "" ||
		request.Job.BindingGrant != BindingGrant(request.Job, request.Selection) {
		return errBindingDenied
	}

	if policy.Local && (a.checkLocalBinding == nil || !a.checkLocalBinding(request.Job)) {
		return errBindingDenied
	}

	resolve, err := policy.Review(request.Job, request.Selection)
	if err != nil || resolve == nil || ctx.Err() != nil {
		return errBindingDenied
	}

	ticket, err := a.prepareBindings(ctx, pid, request)
	if err != nil || ticket == "" {
		return errBindingDenied
	}
	defer a.discardDesktopTicket(ticket)

	request.local = policy.Local
	request.Ticket = ticket
	if err := a.awaitBindingDecision(ctx, request, policy); err != nil {
		return err
	}

	if policy.Local && !a.checkLocalBinding(request.Job) {
		return errBindingDenied
	}
	request.Values, err = resolve(ctx)
	defer clear(request.Values)
	if err != nil || ctx.Err() != nil {
		return errBindingDenied
	}

	// Recheck target, lock state, expiry and revocation after provider UI.
	_, err = a.prepareBindings(ctx, pid, request)
	return err
}

func (a *SecurityAuthority) discardDesktopTicket(ticket string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	if a.forward != nil && a.forward.ticket == ticket {
		a.discardBindings()
	}
}
