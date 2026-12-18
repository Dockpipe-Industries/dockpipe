package remote

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestTerminalChallengeWaitsForConsumptionAndStopsWhenIdle(t *testing.T) {
	_, _, worker, _, _, _, catalog := featureFixture(t)
	catalog.Roots[0].Terminal = true
	service := terminalWorkerService{
		client:           worker,
		catalog:          catalog,
		interactiveUntil: time.Now().Add(time.Minute),
	}
	defer service.discardChallenge()

	transport := worker.HTTP.Transport
	var challenges, exchanges atomic.Int32
	worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v1/machine-challenge":
			challenges.Add(1)
		case "/v1/terminal-worker":
			if service.nextChallenge != nil {
				return nil, errors.New("prefetch started before the broker consumed the current challenge")
			}

			if exchanges.Add(1) == 1 {
				// Fill every remaining slot while this request holds the oldest nonce.
				for index := 1; index < machineChallengesPerIdentity; index++ {
					if _, err := worker.machineNonce(request.Context()); err != nil {
						return nil, err
					}
				}
			}
		}

		return transport.RoundTrip(request)
	})

	response, err := service.exchange(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if service.nextChallenge == nil {
		t.Fatal("expected prefetch after successful interactive exchange")
	}

	service.epoch = response.Epoch
	service.interactiveUntil = time.Time{}
	for range 2 {
		if _, err := service.exchange(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if challenges.Load() != machineChallengesPerIdentity+2 || exchanges.Load() != 3 || service.nextChallenge != nil {
		t.Fatal("expected one fresh challenge per exchange and no idle prefetch")
	}
}

func TestTerminalChallengeDisconnectDoesNotPrefetchOrReplay(t *testing.T) {
	_, _, worker, _, _, _, catalog := featureFixture(t)
	service := terminalWorkerService{
		client:           worker,
		catalog:          catalog,
		interactiveUntil: time.Now().Add(time.Minute),
	}
	defer service.discardChallenge()

	transport := worker.HTTP.Transport
	var challenges, exchanges atomic.Int32
	disconnected := errors.New("simulated disconnect")
	worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/machine-challenge" {
			challenges.Add(1)
			return transport.RoundTrip(request)
		}

		exchanges.Add(1)
		return nil, disconnected
	})

	_, err := service.exchange(t.Context())
	if !errors.Is(err, disconnected) || service.nextChallenge != nil {
		t.Fatal("failed exchange left a pending challenge")
	}
	if exchanges.Load() != 1 || challenges.Load() != 1 {
		t.Fatal("unexpected retry or prefetch after disconnect")
	}
}

func TestTerminalChallengeShutdownCancelsPendingRequest(t *testing.T) {
	_, _, worker, _, _, _, catalog := featureFixture(t)
	service := terminalWorkerService{
		client:           worker,
		catalog:          catalog,
		interactiveUntil: time.Now().Add(time.Minute),
	}
	defer service.discardChallenge()

	transport := worker.HTTP.Transport
	started := make(chan struct{})
	var challenges atomic.Int32
	var cancelled atomic.Bool
	worker.HTTP.Transport = machineTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/machine-challenge" && challenges.Add(1) == 2 {
			close(started)
			<-request.Context().Done()
			cancelled.Store(errors.Is(request.Context().Err(), context.Canceled))
			return nil, request.Context().Err()
		}

		return transport.RoundTrip(request)
	})

	if _, err := service.exchange(t.Context()); err != nil {
		t.Fatal(err)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("prefetch did not start")
	}

	if err := service.cancelSessions(); err != nil {
		t.Fatal(err)
	}
	if !cancelled.Load() || service.nextChallenge != nil {
		t.Fatal("shutdown did not cancel and join the outstanding challenge")
	}
}
