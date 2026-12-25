package remote

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
)

var errBindingDenied = errors.New("binding approval unavailable, expired or outside its authorized scope")

// Only the same-user security socket accepts these requests. No operation
// returns values to the caller, including the client that populated the lease.
type bindingRequest struct {
	local     bool
	Broker    string              `json:"broker"`
	Job       contract.Submission `json:"job"`
	Selection secretenv.Selection `json:"selection"`
	Scope     string              `json:"scope"`
	Seconds   int                 `json:"seconds,omitempty"`
	Reuse     bool                `json:"reuse,omitempty"`
	Ticket    string              `json:"ticket,omitempty"`
	Values    map[string]string   `json:"values,omitempty"`
}

// One active approval per OS authority. The pending assignment is one-use,
// even when a later job may request reuse of the underlying material.
type bindingLease struct {
	local     bool
	review    *bindingReviewState
	scope     string
	operation contract.Submission
	pending   contract.Submission
	deadline  time.Time
	handoff   time.Time
	reusable  bool
	pid       int
	ticket    string
	payload   []byte
}

// BindingGrant identifies an exact operation on a paired machine. A worker
// chooses grants at startup, before its live generation and job IDs exist.
func BindingGrant(job contract.Submission, selection secretenv.Selection) string {
	if selection.Validate() != nil {
		return ""
	}
	for _, name := range selection.Bindings {
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "DOCKPIPE_") || strings.HasPrefix(upper, "LD_") ||
			strings.HasPrefix(upper, "DYLD_") {
			return ""
		}
		switch upper {
		case "PATH", "HOME", "SHELL", "BASH_ENV", "ENV", "IFS", "COMSPEC", "SYSTEMROOT":
			return ""
		}
	}
	selection.Bindings = slices.Clone(selection.Bindings)
	slices.Sort(selection.Bindings)
	fields := []any{"dockpipe.remote.bindings/v1", job.Node, job.Target.Fingerprint, job.Root, job.BundleHash, selection}
	data, _ := json.Marshal(fields)
	return bodyDigest(data)
}

// AuthorizeForwarding requires a fresh native approval before calling the
// sender's resolver. Reuse cannot prompt, resolve again or extend a lease.
func AuthorizeForwarding(ctx context.Context,
	client *Client,
	job contract.Submission,
	selection secretenv.Selection,
	scope string,
	duration time.Duration,
	reuse bool,
	resolve func(context.Context) (map[string]string, error)) error {
	if client.securityCall == nil || duration < 0 || duration > time.Hour || duration%time.Second != 0 {
		return errBindingDenied
	}

	request := &bindingRequest{
		Broker: client.BrokerKey, Job: job, Selection: selection, Scope: scope,
		Seconds: int(duration / time.Second), Reuse: reuse,
	}
	call := SecurityRequest{Action: "forward", Forward: request}
	response, err := client.securityCall(ctx, call)
	if err != nil || reuse {
		return err
	}
	if response.Ticket == "" || resolve == nil {
		return errBindingDenied
	}

	request.Ticket = response.Ticket
	request.Values, err = resolve(ctx)
	if err != nil {
		return err
	}
	defer clear(request.Values)
	_, err = client.securityCall(ctx, call)
	return err
}

// prepareBindings never holds the authority lock during native authentication
// or a broker lookup. A lock or revocation invalidates pending resolution.
func (a *SecurityAuthority) prepareBindings(ctx context.Context,
	pid int,
	request bindingRequest) (string, error) {
	defer clear(request.Values)
	job := request.Job
	scope, err := hex.DecodeString(request.Scope)
	if err != nil || len(scope) != 32 || request.Broker != a.audience || job.Validate() != nil ||
		job.BindingGrant == "" || job.BindingGrant != BindingGrant(job, request.Selection) ||
		request.Seconds < 0 || request.Seconds > 3600 || a.checkTarget == nil || !a.checkTarget(job) {
		return "", errBindingDenied
	}

	approve := !request.Reuse && request.Ticket == ""
	var generation, revision uint64
	if approve {
		if request.Values != nil {
			return "", errBindingDenied
		}
		a.mutex.Lock()
		revision = a.forwardRevision
		err := a.checkLocked()
		a.mutex.Unlock()
		if err != nil {
			return "", err
		}

		var release func()
		generation, release, err = a.authenticate(ctx, pid)
		if err != nil {
			return "", errBindingDenied
		}
		defer release()
	}

	a.Sample(ctx)
	if approve && !a.checkTarget(job) {
		return "", errBindingDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	if ctx.Err() != nil || a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked {
		return "", errBindingDenied
	}

	a.expireBindings()
	now := a.now()
	operation := job
	operation.ID = ""
	if approve {
		if generation != a.generation || revision != a.forwardRevision {
			return "", errBindingDenied
		}
		ticket, err := Secret()
		if err != nil {
			return "", errBindingDenied
		}
		deadline := now.Add(2 * time.Minute)
		if request.Seconds > 0 {
			deadline = now.Add(time.Duration(request.Seconds) * time.Second)
		}

		a.discardBindings()
		a.forward = &bindingLease{
			scope: request.Scope, operation: operation, pending: job,
			deadline: deadline, reusable: request.Seconds > 0, ticket: ticket, pid: pid,
		}
		return ticket, nil
	}

	lease := a.forward
	if lease == nil || lease.scope != request.Scope || lease.operation != operation {
		return "", errBindingDenied
	}
	if request.Reuse {
		if request.Ticket != "" || request.Values != nil || request.Seconds != 0 ||
			!lease.reusable || lease.payload == nil || lease.pending.ID != "" {
			return "", errBindingDenied
		}
		lease.pending = job
	} else {
		if lease.pending != job || lease.pid != pid || request.Ticket != lease.ticket ||
			len(request.Values) != len(request.Selection.Bindings) {
			return "", errBindingDenied
		}
		for _, key := range request.Selection.Bindings {
			if value, exists := request.Values[key]; !exists || strings.ContainsRune(value, 0) {
				return "", errBindingDenied
			}
		}
		lease.ticket = ""
		lease.local = request.local
		lease.payload, err = json.Marshal(bindingPayload{Environment: request.Selection.Environment, Values: request.Values})
		// Desktop resolution skips the client upload, so enforce the IPC
		// payload budget here as well.
		if err != nil || len(lease.payload) > securityIPCBytes {
			a.discardBindings()
			return "", errBindingDenied
		}
	}
	lease.handoff = now.Add(time.Minute)
	return "", nil
}

func (a *SecurityAuthority) discardBindings() {
	if a.forward != nil {
		a.forward.review.finish(false)
		clear(a.forward.payload)
		a.forward = nil
	}
}

func (a *SecurityAuthority) expireBindings() {
	lease := a.forward
	if lease == nil {
		return
	}
	now := a.now()
	if !securityBefore(now, lease.deadline) {
		a.discardBindings()
	} else if lease.payload != nil && !securityBefore(now, lease.handoff) {
		if lease.reusable {
			lease.pending = contract.Submission{}
		} else {
			a.discardBindings()
		}
	}
}

// clearPendingHandoff runs only after a cancellation or result was persisted.
func (b *Broker) clearPendingHandoff(job contract.Submission) {
	if job.BindingGrant == "" || b.security == nil {
		return
	}

	a := b.security
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.forward != nil && a.forward.pending == job {
		a.consumeHandoff()
	}
}

// consumeHandoff requires the authority lock. Reuse retains the fixed deadline.
func (a *SecurityAuthority) consumeHandoff() {
	if a.forward.reusable {
		a.forward.pending = contract.Submission{}
	} else {
		a.discardBindings()
	}
}

func (a *SecurityAuthority) pendingBindings(job contract.Submission) bool {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.bindingReady(job)
}

func (a *SecurityAuthority) bindingReady(job contract.Submission) bool {
	a.expireBindings()
	return a.checkLocked() == nil && a.snapshot.LockKnown && !a.snapshot.Locked &&
		a.forward != nil && a.forward.payload != nil && a.forward.pending == job
}
