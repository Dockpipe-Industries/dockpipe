package remote

import "context"

func alternativeAuth(permission string) bool {
	return permission == "dockpipe-auth" || permission == "pam-user"
}

// Caller holds the authority mutex. Local and mobile decisions share the
// same one-shot state, including the original requester and deadline.
func (a *SecurityAuthority) localReviewCurrent(state *bindingReviewState) bool {
	return state != nil && state == a.hostReview && !state.finished &&
		state.review.Host != nil && alternativeAuth(state.review.Host.Permission) &&
		a.desktopForward.TrustedPhoneAuth && state.biometric != nil &&
		a.now().Before(state.review.Expires) && a.checkLocked() == nil &&
		a.snapshot.LockKnown && !a.snapshot.Locked
}

func (a *SecurityAuthority) pendingLocalReview() (*BindingReview, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	if !a.localReviewCurrent(a.hostReview) {
		return nil, errAccessDenied
	}

	review := a.hostReview.review
	return &review, nil
}

// Start only after the request is visible to the enrolled phone. Native
// unavailability or dismissal leaves the other method available. An explicit
// Dockpipe denial closes both. Join before returning to the IPC client.
func (a *SecurityAuthority) startLocalPrompt(ctx context.Context, pid int, state *bindingReviewState) func() {
	a.mutex.Lock()
	if !a.localReviewCurrent(state) {
		a.mutex.Unlock()
		return func() {}
	}
	digest := state.review.Digest()
	a.mutex.Unlock()

	prompt, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = a.decideLocalReview(prompt, pid, digest, true)
	}()

	return func() {
		cancel()
		<-stopped
	}
}

func (a *SecurityAuthority) decideLocalReview(ctx context.Context, pid int, digest string, approve bool) error {
	a.mutex.Lock()
	state := a.hostReview
	if ctx.Err() != nil || !a.localReviewCurrent(state) || state.review.Digest() != digest {
		a.mutex.Unlock()
		return errAccessDenied
	}

	if !approve {
		state.finish(false)
		a.audit("remote.approval", "Host authentication denied locally.", "not approved")
		a.mutex.Unlock()
		return nil
	}
	a.mutex.Unlock()

	// A decision on another surface cancels this native prompt.
	prompt, cancel := context.WithDeadline(ctx, state.review.Expires)
	defer cancel()
	go func() {
		select {
		case <-state.done:
			cancel()
		case <-prompt.Done():
		}
	}()

	generation, release, err := a.authenticate(prompt, pid)
	if err != nil {
		return errAccessDenied
	}
	defer release()

	a.mutex.Lock()
	defer a.mutex.Unlock()
	if prompt.Err() != nil || generation != a.generation || !a.localReviewCurrent(state) || state.review.Digest() != digest {
		return errAccessDenied
	}

	state.localAuthenticated = true
	state.finish(true)
	a.audit("remote.approval", "Host authentication verified locally.", "approved once")
	return nil
}
