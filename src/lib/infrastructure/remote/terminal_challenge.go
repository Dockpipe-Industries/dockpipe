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

func (service *terminalWorkerService) exchangeChallenge(current, lifetime context.Context) (string, error) {
	var nonce string
	var err error

	if pending := service.nextChallenge; pending != nil {
		service.nextChallenge = nil
		select {
		case <-current.Done():
			pending.cancel()
			<-pending.done
			return "", current.Err()
		case <-pending.done:
			nonce, err = pending.nonce, pending.err
		}
	} else {
		nonce, err = service.client.machineNonce(current)
	}

	if err != nil || !time.Now().Before(service.interactiveUntil) {
		return nonce, err
	}

	// Overlap just the next challenge with this signed exchange. Its lifetime
	// spans the response, but remains bounded even if the worker stalls.
	ctx, cancel := context.WithTimeout(lifetime, 2*time.Second)
	next := &terminalChallenge{cancel: cancel, done: make(chan struct{})}
	service.nextChallenge = next

	client := service.client
	go func() {
		defer close(next.done)
		defer cancel()

		next.nonce, next.err = client.machineNonce(ctx)
	}()

	return nonce, nil
}
