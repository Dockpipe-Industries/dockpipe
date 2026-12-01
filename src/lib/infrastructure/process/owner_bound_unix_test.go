//go:build linux || darwin

package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestOwnerBoundStopsProviderTreeAfterParentExit(t *testing.T) {
	const helper = "DOCKPIPE_TEST_OWNER_BOUND_HELPER"
	if directory := os.Getenv(helper); directory != "" {
		command := exec.CommandContext(context.Background(), "/bin/sh", "-c", `
(sleep 2; printf 'provider finished\n' > finished) &
printf '%s\n' "$$" > ready.tmp
mv ready.tmp ready
wait
`)
		command.Dir = directory
		if err := RunOwnerBound(command); err != nil {
			t.Fatal(err)
		}
		return
	}

	directory := t.TempDir()
	owner := exec.Command(os.Args[0], "-test.run", "^TestOwnerBoundStopsProviderTreeAfterParentExit$")
	owner.Env = append(os.Environ(), helper+"="+directory)
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	ownerWaited := false
	t.Cleanup(func() {
		if !ownerWaited {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	})

	ready := filepath.Join(directory, "ready")
	deadline := time.Now().Add(5 * time.Second)
	var group int
	for time.Now().Before(deadline) {
		value, err := os.ReadFile(ready)
		if err == nil {
			group, err = strconv.Atoi(strings.TrimSpace(string(value)))
			if err != nil || group <= 1 || group == owner.Process.Pid {
				t.Fatalf("invalid independently owned provider group: %q", value)
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if group <= 1 {
		t.Fatal("owner did not start its provider process")
	}

	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err := owner.Wait()
	ownerWaited = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected the owner to be hard-stopped: %v", err)
	}

	time.Sleep(2300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(directory, "finished")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("provider descendant survived loss of its owner: %v", err)
	}
}
