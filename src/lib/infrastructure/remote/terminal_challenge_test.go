package remote

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestTerminalChallengeOverlapsOneExchangeAndStopsWhenIdle(t *testing.T) {
	_, _, worker, _, _, _, catalog := featureFixture(t)
	catalog.Roots[0].Terminal = true
	service := terminalWorkerService{
		client:           worker,
		catalog:          catalog,
		interactiveUntil: time.Now().Add(time.Minute),
	}
	defer service.discardChallenge()

	transport := worker.HTTP.Transport
	secondChallenge := make(chan struct{})
	var challenges, exchanges atomic.Int32
	worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v1/machine-challenge":
			if challenges.Add(1) == 2 {
				close(secondChallenge)
			}
		case "/v1/terminal-worker":
			if exchanges.Add(1) == 1 {
				// Serial challenge acquisition would time out at this barrier.
				select {
				case <-secondChallenge:
				case <-request.Context().Done():
					return nil, request.Context().Err()
				}
			}
		}

		return transport.RoundTrip(request)
	})

	response, err := service.exchange(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	service.epoch = response.Epoch
	service.interactiveUntil = time.Time{}
	for range 2 {
		if _, err := service.exchange(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if challenges.Load() != 3 || exchanges.Load() != 3 || service.nextChallenge != nil {
		t.Fatal("expected one fresh challenge per exchange and no idle prefetch")
	}
}

func TestTerminalChallengeDisconnectCancelsPendingRequestWithoutReplay(t *testing.T) {
	_, _, worker, _, _, _, catalog := featureFixture(t)
	service := terminalWorkerService{
		client:           worker,
		catalog:          catalog,
		interactiveUntil: time.Now().Add(time.Minute),
	}
	defer service.discardChallenge()

	transport := worker.HTTP.Transport
	started := make(chan struct{})
	var challenges, exchanges atomic.Int32
	var cancelled atomic.Bool
	disconnected := errors.New("simulated disconnect")
	worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/machine-challenge" {
			if challenges.Add(1) == 1 {
				return transport.RoundTrip(request)
			}

			close(started)
			<-request.Context().Done()
			cancelled.Store(errors.Is(request.Context().Err(), context.Canceled))
			return nil, request.Context().Err()
		}

		exchanges.Add(1)
		select {
		case <-started:
			return nil, disconnected
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
	})

	_, err := service.exchange(t.Context())
	if !errors.Is(err, disconnected) || !cancelled.Load() || service.nextChallenge != nil {
		t.Fatal("failed exchange did not discard and join the outstanding challenge")
	}
	if exchanges.Load() != 1 || challenges.Load() != 2 {
		t.Fatal("unexpected retry after disconnect")
	}
}
