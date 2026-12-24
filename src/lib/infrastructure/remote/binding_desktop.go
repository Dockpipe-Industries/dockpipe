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
	Scope  string
	Review func(contract.Submission, secretenv.Selection) (DesktopResolution, error)
}

type DesktopResolution func(context.Context) (map[string]string, error)

func (a *SecurityAuthority) EnableDesktopForwarding(policy DesktopForwarding) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	if policy.Review == nil || policy.Scope == "" || a.desktopForward.Review != nil {
		return errBindingDenied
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

	if policy.Review == nil || policy.Scope != request.Scope || request.Broker != a.audience ||
		request.Values != nil || request.Ticket != "" || request.Reuse || request.Seconds != 0 ||
		request.Job.Root != "" || request.Job.Validate() != nil || request.Job.BindingGrant == "" ||
		request.Job.BindingGrant != BindingGrant(request.Job, request.Selection) {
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

	request.Ticket = ticket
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
