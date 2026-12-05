//go:build linux

package infrastructure

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ownedprocess "dockpipe/src/lib/infrastructure/process"
)

func TestHostInlineContextCancelsActiveProcessAndCleansRegistryLinux(t *testing.T) {
	workdir := t.TempDir()
	cwd := filepath.Join(workdir, "step")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	env := append(os.Environ(),
		"DOCKPIPE_WORKDIR="+workdir,
		"DOCKPIPE_STEP_CWD="+cwd,
		"DOCKPIPE_HOST_SCRIPT_SPINNER=0",
		"DOCKPIPE_OBSERVABILITY=off",
		"DOCKPIPE_SKIP_HOST_CLEANUP=1",
	)
	result := make(chan error, 1)
	go func() {
		result <- RunHostCommandWithContext(ctx, "printf ready > ready; sleep 10; printf unexpected > after", env, "bash")
	}()

	ready := filepath.Join(cwd, "ready")
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if value, err := os.ReadFile(ready); err == nil && string(value) == "ready" {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("host command returned before readiness: %v", err)
		case <-ctx.Done():
			t.Fatal("host command did not reach its actual working directory")
		case <-ticker.C:
		}
	}

	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("active context cancellation was lost: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("context did not reach the active host process owner")
	}
	if _, err := os.Stat(filepath.Join(cwd, "after")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("post-cancellation command ran: %v", err)
	}
	entries, err := os.ReadDir(HostRunsDir(workdir))
	if err != nil || len(entries) != 0 {
		t.Fatalf("completed host custody retained registry artifacts: %v, %v", entries, err)
	}
}

func TestHostCommandJoinsBothStreamsInOneBuffer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	env := append(os.Environ(),
		"DOCKPIPE_WORKDIR="+t.TempDir(),
		"DOCKPIPE_HOST_SCRIPT_SPINNER=0",
		"DOCKPIPE_OBSERVABILITY=off",
		"DOCKPIPE_SKIP_HOST_CLEANUP=1",
	)
	const command = "printf 'stdout\n%.0s' {1..512}; printf 'stderr\n%.0s' {1..512} >&2"
	var output bytes.Buffer
	if err := RunHostCommandWithOutput(ctx, command, env, "bash", &output); err != nil {
		t.Fatal(err)
	}

	for _, stream := range []string{"stdout", "stderr"} {
		if count := strings.Count(output.String(), stream+"\n"); count != 512 {
			t.Errorf("%s produced %d of 512 lines", stream, count)
		}
	}
}

func TestLegacyHostCommandDrainsBufferedOutputAfterRootExit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	workdir := t.TempDir()
	env := append(os.Environ(),
		"DOCKPIPE_WORKDIR="+workdir,
		"DOCKPIPE_STEP_CWD="+workdir,
		"DOCKPIPE_HOST_SCRIPT_SPINNER=0",
		"DOCKPIPE_OBSERVABILITY=off",
		"DOCKPIPE_SKIP_HOST_CLEANUP=1",
	)
	command := exec.CommandContext(ctx, "/bin/sh", "-c",
		"printf 'before\\n'; while [ ! -f ready ]; do sleep 0.01; done; printf 'after\\n'")
	rootReaped := make(chan struct{})
	run := func(cmd *exec.Cmd, observe ownedprocess.HostStartedObserver, _, _ func()) error {
		if err := cmd.Start(); err != nil {
			close(rootReaped)
			return errors.Join(err, observe(cmd)(err))
		}

		finish := observe(cmd)
		waitErr := waitHostScriptWithSignalForward(cmd)
		close(rootReaped)
		return errors.Join(waitErr, finish(waitErr))
	}

	var result bytes.Buffer
	output := &hostScriptOutputWriter{dest: &result, onFirst: func() {
		if err := os.WriteFile(filepath.Join(workdir, "ready"), nil, 0o600); err != nil {
			t.Errorf("release host command: %v", err)
		}
		// Delay the reader until the shell has written its final output and
		// the supervisor has reaped it.
		select {
		case <-rootReaped:
		case <-ctx.Done():
			t.Error("host command did not exit while the output reader was paused")
		}
	}}
	streams := hostScriptProcessIO{stdout: output, stderr: os.Stderr}
	if err := runHostScriptProcessObservedOutput("fixture.sh", command, env, run, terminateRunHostProcess, false, ctx.Err, streams); err != nil {
		t.Fatal(err)
	}
	if got := result.String(); got != "before\nafter\n" {
		t.Fatalf("host command lost buffered output: %q", got)
	}
}

func TestLegacyHostCommandDoesNotWaitForBackgroundOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	workdir := t.TempDir()
	defer func() {
		if err := os.WriteFile(filepath.Join(workdir, "release"), nil, 0o600); err != nil {
			t.Errorf("release background command: %v", err)
		}
	}()
	env := append(os.Environ(),
		"DOCKPIPE_WORKDIR="+workdir,
		"DOCKPIPE_STEP_CWD="+workdir,
		"DOCKPIPE_HOST_SCRIPT_SPINNER=0",
		"DOCKPIPE_OBSERVABILITY=off",
		"DOCKPIPE_SKIP_HOST_CLEANUP=1",
	)
	const command = `(
			for ((attempt = 0; attempt < 200; attempt++)); do
				if [[ -f release ]]; then exit; fi
				sleep 0.03
			done
		) &
	`
	result := make(chan error, 1)
	go func() { result <- RunHostCommandWithContext(ctx, command, env, "bash") }()

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("host command with background output: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("host command waited for a background writer after the root exited")
	}
}

func TestHostCommandCancellationWithBlockedOutputReleasesRegistry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	workdir := t.TempDir()
	env := append(os.Environ(),
		"DOCKPIPE_WORKDIR="+workdir,
		"DOCKPIPE_HOST_SCRIPT_SPINNER=0",
		"DOCKPIPE_OBSERVABILITY=off",
		"DOCKPIPE_SKIP_HOST_CLEANUP=1",
	)
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	writer := hostOutputWriterFunc(func(data []byte) (int, error) {
		close(entered)
		<-release
		return len(data), nil
	})

	result := make(chan error, 1)
	go func() {
		result <- RunHostCommandWithOutput(ctx, "printf 'ready\\n'; sleep 30", env, "bash", writer)
	}()
	select {
	case <-entered:
	case err := <-result:
		t.Fatalf("host command returned before writing: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("host command did not write its readiness output")
	}

	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("host command lost cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host command waited for the blocked writer")
	}
	entries, err := os.ReadDir(HostRunsDir(workdir))
	if err != nil || len(entries) != 0 {
		t.Fatalf("cancelled host command retained custody: %v, %v", entries, err)
	}
}
