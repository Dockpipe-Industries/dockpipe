package remote

import (
	"context"
	"encoding/json"
	"runtime"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const (
	BindingReviewPath   = "/v1/binding-review"
	BindingDecisionPath = "/v1/binding-decision"
)

// BindingReview is the complete public description. The desktop project,
// provider parameters, IPC ticket and resolved values stay on the host.
type BindingReview struct {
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
	biometric *contract.PendingMobileApproval
	review    BindingReview
	session   string
	approved  bool
	finished  bool
	done      chan struct{}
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
		done: make(chan struct{}),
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

// Called under the broker mutex by signed scoped session admission.
func (b *Broker) bindingDecision(session, key, path string, raw []byte) (any, error) {
	a := b.security
	if a == nil {
		return nil, errAccessDenied
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.expireBindings()
	if a.forward == nil || a.forward.review == nil || a.checkLocked() != nil || !a.snapshot.LockKnown || a.snapshot.Locked {
		return nil, errAccessDenied
	}

	state := a.forward.review
	if state.finished || state.review.Device != remoteidentity.Fingerprint(key) || session == "" ||
		state.session != "" && state.session != session {
		return nil, errAccessDenied
	}

	if path == BindingReviewPath {
		if Decode(raw, &struct{}{}) != nil {
			return nil, errAccessDenied
		}
		state.session = session
		return state.review, nil
	}

	var decision BindingDecision
	if path != BindingDecisionPath || state.session != session || Decode(raw, &decision) != nil ||
		decision.Digest != state.review.Digest() || decision.Decision != "approve" && decision.Decision != "deny" {
		return nil, errAccessDenied
	}

	if !state.acceptBiometric(a.now(), decision) {
		return nil, errAccessDenied
	}
	state.finish(decision.Decision == "approve")
	return struct{}{}, nil
}

// The broker mutex protects enrollment and session validity.
func (b *Broker) bindingReviewerCurrent(state *bindingReviewState) bool {
	if state == nil {
		return true
	}

	record, ok := b.scopedSessions[state.session]
	return ok && state.approved && remoteidentity.Fingerprint(record.key) == state.review.Device && b.scopedSessionCurrent(record)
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
		review.Job.Validate() != nil || review.Job.Root != "" || review.Job.BindingGrant == "" ||
		review.Job.BindingGrant != BindingGrant(review.Job, review.Selection) ||
		!validMachineNonce(review.Nonce) || !validMachineNonce(review.Scope) ||
		!now.Before(review.Expires) || review.Expires.After(now.Add(2*time.Minute)) {
		return BindingReview{}, errBindingDenied
	}
	return review, nil
}
