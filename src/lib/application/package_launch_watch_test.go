package application

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestWatchedApplication closes the host input after the child confirms receipt
// of a request. The child deliberately stops reading while doing its work.
func TestWatchedApplication(t *testing.T) {
	if os.Getenv("DOCKPIPE_TEST_WATCHED_CHILD") == "1" {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil || line != "request\n" {
			os.Exit(2)
		}

		fmt.Println("working")
		time.Sleep(time.Minute)
		os.Exit(3)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWatchedApplication$")
	command.Env = append(os.Environ(), "DOCKPIPE_TEST_WATCHED_CHILD=1")
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	input, host := io.Pipe()
	defer input.Close()
	defer host.Close()
	done := make(chan error, 1)
	go func() {
		done <- runWatchedApplication(command, input, cancel)
	}()
	go func() {
		_, _ = io.WriteString(host, "request\n")
	}()
	message, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || message != "working\n" {
		t.Fatalf("missing child acknowledgement: %q, %v", message, err)
	}

	if err := host.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err == nil || ctx.Err() != context.Canceled || command.ProcessState == nil {
			t.Fatalf("expected cancellation and child cleanup: %v, %v", err, ctx.Err())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("child outlived the desktop shutdown deadline")
	}
}

func TestWatchedApplicationBlockedWrite(t *testing.T) {
	if os.Getenv("DOCKPIPE_TEST_STALLED_CHILD") == "1" {
		time.Sleep(time.Minute)
		os.Exit(3)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWatchedApplicationBlockedWrite$")
	command.Env = append(os.Environ(), "DOCKPIPE_TEST_STALLED_CHILD=1")

	// The host has already closed its input. The child never drains the first
	// pipe buffer, so a synchronous copy would never reach EOF.
	input := bytes.NewReader(make([]byte, 4*1024*1024))
	started := time.Now()
	err := runWatchedApplication(command, input, cancel)
	if err == nil || ctx.Err() != context.Canceled || command.ProcessState == nil {
		t.Fatalf("expected cancellation and child cleanup: %v, %v", err, ctx.Err())
	}
	if time.Since(started) >= 2*time.Second {
		t.Fatal("blocked child outlived the desktop shutdown deadline")
	}
}
