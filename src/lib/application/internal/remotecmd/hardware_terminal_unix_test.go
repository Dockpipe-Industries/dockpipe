//go:build linux || darwin

package remotecmd

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestTerminalReadRejectsInvalidDescriptorBeforePolling(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	terminal := contextTerminalIO{ctx: context.Background(), file: file}
	if _, err := terminal.Read(make([]byte, 1)); err == nil || !strings.Contains(err.Error(), "descriptor") {
		t.Fatalf("invalid descriptor did not fail before native polling: %v", err)
	}
}

func TestTerminalReadWaitsForControllingTTYOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin terminal regression")
	}

	terminal, err := newTerminalHardwareInteraction()
	if err != nil {
		t.Skip("requires a controlling terminal")
	}
	defer terminal.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	input := contextTerminalIO{ctx: ctx, file: terminal.file}
	if _, err := input.Read(make([]byte, 1)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("idle controlling terminal should wait for cancellation: %v", err)
	}
}
