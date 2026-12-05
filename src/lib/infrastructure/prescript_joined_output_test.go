package infrastructure

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestJoinedHostOutputReturnsWhenDestinationStalls(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	entered := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	defer close(release)
	writer := newJoinedHostOutput(ctx, hostOutputWriterFunc(func(data []byte) (int, error) {
		close(entered)
		<-release
		close(finished)
		return len(data), nil
	}))
	result := make(chan error, 1)
	go func() {
		_, err := io.WriteString(writer, "output")
		result <- err
	}()

	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("writer never received host output")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation waited for the blocked output destination")
	}
	select {
	case <-finished:
		t.Fatal("test destination completed before it was released")
	default:
	}
}

type hostOutputWriterFunc func([]byte) (int, error)

func (write hostOutputWriterFunc) Write(data []byte) (int, error) {
	return write(data)
}
