//go:build windows && (amd64 || arm64)

package osauth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsHelloAcceptsOnlyVerifiedResult(t *testing.T) {
	for _, result := range []int32{-1, 0, 1, 2, 3, 4, 5, 6, 7} {
		if err := windowsHelloVerification(result); (err == nil) != (result == 0) {
			t.Errorf("verification result %d returned %v", result, err)
		}
	}
}

func TestWindowsHelloSessionChangeStaysLatched(t *testing.T) {
	session := windowsHelloSession{id: 5}
	session.observe(wtsSessionLockEvent, 6)
	if session.changed.Load() {
		t.Fatal("a different session invalidated the current verification")
	}

	session.observe(wtsSessionLockEvent, 5)
	session.observe(wtsSessionUnlockEvent, 5)
	if !session.changed.Load() {
		t.Fatal("unlocking the desktop restored an interrupted verification")
	}
}

func TestWindowsAuthenticateRejectsMissingPeerAndCancellationBeforePrompt(t *testing.T) {
	platform := &windowsPlatform{}
	for _, pid := range []int{-1, 0, 1 << 32} {
		if err := platform.Authenticate(context.Background(), pid); err == nil {
			t.Errorf("accepted invalid process ID %d", pid)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := platform.Authenticate(ctx, os.Getpid()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled authentication returned %v", err)
	}
}

func TestWindowsSecurityDirectoryIgnoresEnvironment(t *testing.T) {
	if windows.RtlGetVersion().BuildNumber < windowsHelloMinimumBuild {
		t.Skip("Windows 11 is required for native remote access security")
	}

	localAppData, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT_PATH)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())

	directory, err := securityDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(localAppData, "Dockpipe", "security"); directory != want {
		t.Fatalf("security directory = %q, want %q", directory, want)
	}
}
