package remote

import (
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const (
	ApprovalInboxPath   = "/v1/approval-inbox"
	BindingReviewPath   = "/v1/binding-review"
	BindingDecisionPath = "/v1/binding-decision"
)

// BindingReview is the complete public description. The desktop project,
// provider parameters, IPC ticket and resolved values stay on the host.
type BindingReview struct {
	Host           *HostApproval       `json:"host_request,omitempty"`
	BiometricKey   string              `json:"biometric_key,omitempty"`
	BrokerPlatform string              `json:"broker_platform,omitempty"`
	Local          bool                `json:"local"`
	Job            contract.Submission `json:"job"`
	Selection      secretenv.Selection `json:"selection"`
	Scope          string              `json:"sender_scope"`
	Broker         string              `json:"broker_fingerprint"`
	Device         string              `json:"approver_fingerprint"`
	Nonce          string              `json:"nonce"`
	Expires        time.Time           `json:"expires_at"`
	Risk           string              `json:"risk"`
	RequirePAM     bool                `json:"require_pam"`
}

func (review BindingReview) Digest() string {
	data, _ := json.Marshal(review)
	return Hash("dockpipe.binding-review/v1\x00" + string(data))
}

type BindingDecision struct {
	Proof    *BindingProof `json:"proof,omitempty"`
	Digest   string        `json:"review_digest"`
	Decision string        `json:"decision"`
}

// Lives with the one-use lease. Only a signed, currently enrolled session
// can read the challenge or decide it. Neither operation extends its expiry.
type bindingReviewState struct {
	biometric          *contract.PendingMobileApproval
	review             BindingReview
	session            string
	readers            map[string]bool
	delegated          bool
	allowNetwork       bool
	localAuthenticated bool
	approved           bool
	finished           bool
	done               chan struct{}
}

func (state *bindingReviewState) finish(approved bool) {
	if state != nil && !state.finished {
		state.finished = true
		state.approved = approved
		close(state.done)
	}
}

func (a *SecurityAuthority) startBindingReview(request bindingRequest, policy DesktopForwarding) (*bindingReviewState, error) {
	nonce, err := Secret()
	if err != nil {
		return nil, errBindingDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	if !a.liveDesktopTicket(request) {
		return nil, errBindingDenied
	}
	state := &bindingReviewState{
		review: BindingReview{
			Local:      policy.Local,
			Job:        request.Job,
			Selection:  request.Selection,
			Scope:      request.Scope,
			Device:     policy.Approver,
			Broker:     remoteidentity.Fingerprint(a.audience),
			Nonce:      nonce,
			Expires:    a.forward.deadline.UTC(),
			RequirePAM: policy.StepUp != nil,
			Risk:       "One execution. The selected worker and workflow can read the selected values.",
		},
		delegated:    policy.Approver == "network",
		allowNetwork: policy.AllowNetwork,
		readers:      make(map[string]bool),
		done:         make(chan struct{}),
	}
	if policy.BiometricKey != "" {
		state.review.BiometricKey = policy.BiometricKey
		state.review.BrokerPlatform = runtime.GOOS
		state.biometric, err = contract.NewPendingMobileApproval(state.review.biometricRequest())
		if err != nil {
			return nil, errBindingDenied
		}
	}

	a.forward.review = state
	return state, nil
}

func (a *SecurityAuthority) liveDesktopTicket(request bindingRequest) bool {
	a.expireBindings()
	return a.forward != nil && a.forward.ticket == request.Ticket && a.forward.pending == request.Job &&
		a.checkLocked() == nil && a.snapshot.LockKnown && !a.snapshot.Locked
}

// A scoped session alone never grants review authority. Match one complete
// network rule, including the exact captured destination and workflow.
func (b *Broker) mayReviewBinding(record scopedSessionRecord, review BindingReview) bool {
	source := record.source
	target := review.Job.Target
	if review.Host != nil {
		target.Node = review.Host.Host.Node
		target.Fingerprint = review.Host.Host.Fingerprint
	}
	if b.state.AccessPolicy == nil || source.Node == target.Node ||
		source.Fingerprint == target.Fingerprint || source.Fingerprint == review.Broker ||
		remoteidentity.Fingerprint(record.key) == review.Broker {
		return false
	}

	for _, grant := range b.accessGrants(record.key, target.Node, target.Fingerprint) {
		if review.Host != nil {
			if grant.Feature == "approvals.host" && slices.Contains(grant.Profiles, review.Host.Permission) {
				return true
			}
			continue
		}
		if grant.Feature == "approvals.bindings" && slices.Contains(grant.Bundles, review.Job.BundleHash) {
			return true
		}
	}
	return false
}

// Called under the broker mutex by signed scoped session admission.
func (b *Broker) bindingDecision(session, key, path string, raw []byte) (any, error) {
	a := b.security
	if a == nil {
		return nil, errAccessDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.expireBindings()
	if a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked {
		return nil, errAccessDenied
	}

	state := a.hostReview
	if state == nil && a.forward != nil {
		state = a.forward.review
	}
	if state == nil || !a.now().Before(state.review.Expires) || state.finished || session == "" {
		return nil, errAccessDenied
	}

	review := state.review
	fingerprint := remoteidentity.Fingerprint(key)
	record := b.scopedSessions[session]
	if review.Host != nil && (!b.accessEnrollment(review.Host.Host) ||
		record.source.Node == review.Host.Host.Node || record.source.Fingerprint == review.Host.Host.Fingerprint) {
		return nil, errAccessDenied
	}
	delegated := state.delegated || state.allowNetwork && review.Device != fingerprint
	if delegated {
		if record.key != key || !b.mayReviewBinding(record, review) {
			return nil, errAccessDenied
		}
		review.Device = fingerprint
		review.BiometricKey = ""
	} else if review.Device != fingerprint || state.session != "" && state.session != session {
		return nil, errAccessDenied
	}

	if path == ApprovalInboxPath {
		if Decode(raw, &struct{}{}) != nil {
			return nil, errAccessDenied
		}
		return ApprovalHint{Digest: review.Digest(), Expires: review.Expires}, nil
	}

	if path == BindingReviewPath {
		if Decode(raw, &struct{}{}) != nil {
			return nil, errAccessDenied
		}
		if !delegated {
			state.session = session
		}
		for reader := range state.readers {
			if _, active := b.scopedSessions[reader]; !active {
				delete(state.readers, reader)
			}
		}
		state.readers[session] = true
		return review, nil
	}

	var decision BindingDecision
	if path != BindingDecisionPath || !state.readers[session] || Decode(raw, &decision) != nil ||
		decision.Digest != review.Digest() || decision.Decision != "approve" && decision.Decision != "deny" {
		return nil, errAccessDenied
	}

	if review.Host != nil && review.Host.LocalOnly && decision.Decision == "approve" {
		return nil, errAccessDenied
	}
	if delegated && decision.Proof != nil || !delegated && !state.acceptBiometric(a.now(), decision) {
		return nil, errAccessDenied
	}
	state.session = session
	state.delegated = delegated
	state.review.Device = review.Device
	state.finish(decision.Decision == "approve")
	if state.approved {
		a.audit("remote.approval", "One request approved. Host checks remain required.", "")
	} else {
		a.audit("remote.approval", "Request dismissed or denied.", "not approved")
	}
	return struct{}{}, nil
}

// The broker mutex protects enrollment and session validity.
func (b *Broker) bindingReviewerCurrent(state *bindingReviewState) bool {
	if state == nil {
		return true
	}

	if state.localAuthenticated {
		host := state.review.Host
		return state.approved && host != nil && alternativeAuth(host.Permission) && b.accessEnrollment(host.Host)
	}

	record, ok := b.scopedSessions[state.session]
	return ok && (state.review.Host == nil || b.accessEnrollment(state.review.Host.Host)) && state.approved && remoteidentity.Fingerprint(record.key) == state.review.Device && b.scopedSessionCurrent(record) &&
		(!state.delegated || b.mayReviewBinding(record, state.review))
}

func (a *SecurityAuthority) awaitBindingDecision(ctx context.Context, request bindingRequest, policy DesktopForwarding) error {
	if policy.Approver == "" {
		return nil
	}
	state, err := a.startBindingReview(request, policy)
	if err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return errBindingDenied
	case <-state.done:
	}
	if !state.approved || !a.checkReviewer(state) {
		return errBindingDenied
	}

	if policy.StepUp != nil && policy.StepUp(ctx) != nil {
		return errBindingDenied
	}
	if ctx.Err() != nil || !a.checkTarget(request.Job) || !a.checkReviewer(state) {
		return errBindingDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	if !a.liveDesktopTicket(request) {
		return errBindingDenied
	}
	return nil
}

// ApprovalHint never claims the request or returns display data.
type ApprovalHint struct {
	Digest  string    `json:"digest"`
	Expires time.Time `json:"expires_at"`
}

func (client *Client) ApprovalInbox(ctx context.Context) (ApprovalHint, error) {
	var hint ApprovalHint
	if client.Identity == nil || client.BrokerKey == "" ||
		client.Call(ctx, ApprovalInboxPath, struct{}{}, &hint) != nil ||
		!validMachineNonce(hint.Digest) || !time.Now().Before(hint.Expires) {
		return ApprovalHint{}, errBindingDenied
	}
	return hint, nil
}

func (review BindingReview) validOperation() bool {
	if host := review.Host; host != nil {
		instructions, local := hostInstructions(review.BrokerPlatform, host.Permission)
		return instructions != "" && host.Instructions == instructions && host.LocalOnly == local &&
			host.PID > 0 && contract.ValidID(host.Requester) && contract.ValidID(host.Host.Node) && validMachineNonce(host.Host.Fingerprint) &&
			review.Job == (contract.Submission{}) && review.Selection.Environment == "" && len(review.Selection.Bindings) == 0
	}

	return review.Job.Validate() == nil && review.Job.Root == "" && review.Job.BindingGrant != "" &&
		review.Job.BindingGrant == BindingGrant(review.Job, review.Selection)
}

// ReadBindingReview verifies the description before the UI can display or
// decide it. Signing and anti-replay are owned by the scoped transport.
func (client *Client) ReadBindingReview(ctx context.Context) (BindingReview, error) {
	var review BindingReview
	if client.Identity == nil || client.BrokerKey == "" {
		return review, errBindingDenied
	}
	if err := client.Call(ctx, BindingReviewPath, struct{}{}, &review); err != nil {
		return BindingReview{}, errBindingDenied
	}

	now := time.Now()
	if review.Broker != remoteidentity.Fingerprint(client.BrokerKey) ||
		review.Device != remoteidentity.Fingerprint(client.Identity.PublicKey) ||
		!review.validOperation() ||
		!validMachineNonce(review.Nonce) || !validMachineNonce(review.Scope) ||
		!now.Before(review.Expires) || review.Expires.After(now.Add(2*time.Minute)) {
		return BindingReview{}, errBindingDenied
	}
	return review, nil
}
