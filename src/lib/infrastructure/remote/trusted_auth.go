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

	// The OS prompt is opt-in. An unattended workstation should not prompt
	// just because the user is handling the request on a paired phone.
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
