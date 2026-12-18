package remote

import (
	"context"
	"time"
)

// Only the serial terminal exchange loop owns this slot. The background
// request carries no report or input and uses the normal signed challenge.
type terminalChallenge struct {
	cancel context.CancelFunc
	done   chan struct{}
	nonce  string
	err    error
}

func (service *terminalWorkerService) discardChallenge() {
	if pending := service.nextChallenge; pending != nil {
		pending.cancel()
		<-pending.done
		service.nextChallenge = nil
	}
}

func (service *terminalWorkerService) exchangeChallenge(current context.Context) (string, error) {
	pending := service.nextChallenge
	if pending == nil {
		return service.client.machineNonce(current)
	}

	service.nextChallenge = nil
	select {
	case <-current.Done():
		pending.cancel()
		<-pending.done
		return "", current.Err()
	case <-pending.done:
		return pending.nonce, pending.err
	}
}

func (service *terminalWorkerService) prefetchChallenge(lifetime context.Context) {
	if service.client.Identity == nil || !time.Now().Before(service.interactiveUntil) {
		return
	}

	// Only a verified response confirms the broker consumed the previous
	// nonce. Issuing another sooner can evict it at the per-identity limit.
	ctx, cancel := context.WithTimeout(lifetime, 2*time.Second)
	next := &terminalChallenge{cancel: cancel, done: make(chan struct{})}
	service.nextChallenge = next

	client := service.client
	go func() {
		defer close(next.done)
		defer cancel()

		next.nonce, next.err = client.machineNonce(ctx)
	}()
}
