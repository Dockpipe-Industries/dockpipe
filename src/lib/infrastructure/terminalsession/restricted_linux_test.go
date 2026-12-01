//go:build linux && (amd64 || arm64)

package terminalsession

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func restrictedFixture(t *testing.T) RestrictedProfile {
	t.Helper()
	busybox, err := os.Open("/usr/bin/busybox")
	if err != nil {
		if os.Getenv("DOCKPIPE_REQUIRE_TERMINAL_ISOLATION") == "1" {
			t.Fatalf("required BusyBox fixture is unavailable: %v", err)
		}
		t.Skip("requires a statically linked BusyBox shell fixture")
	}
	defer busybox.Close()

	runtimeRoot, workspace := t.TempDir(), t.TempDir()
	for _, directory := range []string{"bin", "workspace", "dev", "proc", "run", "tmp", "home"} {
		if err := os.Mkdir(filepath.Join(runtimeRoot, directory), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shell, err := os.OpenFile(filepath.Join(runtimeRoot, "bin", "sh"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(shell, busybox)
	if err := errors.Join(copyErr, shell.Close()); err != nil {
		t.Fatal(err)
	}

	return RestrictedProfile{RuntimeRoot: runtimeRoot, Workspace: workspace}
}

func TestRestrictedTerminalIsolation(t *testing.T) {
	for _, writable := range []bool{false, true} {
		name := "read-only"
		if writable {
			name = "writable"
		}

		t.Run(name, func(t *testing.T) {
			checkRestrictedTerminalIsolation(t, writable)
		})
	}
}

func checkRestrictedTerminalIsolation(t *testing.T, writable bool) {
	t.Helper()
	profile := restrictedFixture(t)
	profile.Writable = writable
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	if err := os.WriteFile(filepath.Join(profile.Workspace, "visible"), []byte("allowed"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "host-secret")
	if err := os.WriteFile(outside, []byte("host-only"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(profile.Workspace, "escape")); err != nil {
		t.Fatal(err)
	}
	compiler, err := exec.LookPath("cc")
	if err != nil {
		t.Fatal("requires a C compiler for the socket isolation probe")
	}
	probe := exec.Command(compiler, "-static", "-x", "c", "-o", filepath.Join(profile.RuntimeRoot, "bin", "socket-probe"), "-")
	probe.Stdin = strings.NewReader(`#include <errno.h>
#include <sys/socket.h>
int main(void)
{
    return socket(AF_UNIX, SOCK_STREAM, 0) == -1 && errno == EPERM ? 0 : 1;
}
`)
	if output, err := probe.CombinedOutput(); err != nil {
		t.Fatalf("building socket probe: %v: %s", err, output)
	}

	t.Setenv("SSH_AUTH_SOCK", outside)
	t.Setenv("DOCKER_HOST", outside)

	provider, err := RestrictedProvider(ctx, profile)
	if err != nil {
		if os.Getenv("DOCKPIPE_REQUIRE_TERMINAL_ISOLATION") != "1" && errors.Is(err, ErrRestrictedUnavailable) {
			t.Skipf("restricted terminal provider unavailable: %v", err)
		}
		t.Fatal(err)
	}
	terminal, err := provider(ctx, Profile{}, Size{Columns: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	defer terminal.Stop()

	writeCheck := `! (echo denied > unexpected)`
	if writable {
		writeCheck = `echo approved > unexpected`
	}

	command := `test -r visible && test ! -e escape && test ! -e '` + outside + `' && ` +
		`test -z "$SSH_AUTH_SOCK" && test -z "$DOCKER_HOST" && ` +
		`test ! -e /proc/self/fd/3 && test ! -e /proc/self/fd/4 && test ! -e /proc/self/fd/5 && ` +
		`/bin/socket-probe && echo scratch > "$HOME/private" && ` + writeCheck + ` && echo ISOLATION-"OK"; exit` + "\n"
	if _, err := terminal.Write([]byte(command)); err != nil {
		t.Fatal(err)
	}
	readback := make(chan string, 1)
	go func() {
		output, _ := io.ReadAll(io.LimitReader(terminal, 16<<10))
		readback <- string(output)
	}()
	select {
	case output := <-readback:
		if !strings.Contains(output, "ISOLATION-OK") {
			t.Fatalf("restricted shell failed its filesystem or descriptor checks: %q", output)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := terminal.Wait(); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(filepath.Join(profile.Workspace, "unexpected"))
	if writable {
		if err != nil || string(written) != "approved\n" {
			t.Fatalf("expected write to approved workspace: %q, %v", written, err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal("read-only workspace was writable")
	}
}

func TestRestrictedTerminalRejectsOverlappingAndLinkedRoots(t *testing.T) {
	root := t.TempDir()
	linked := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, linked); err != nil {
		t.Fatal(err)
	}
	if err := (RestrictedProfile{RuntimeRoot: root, Workspace: filepath.Join(root, "workspace")}).Validate(); err == nil {
		t.Fatal("overlapping runtime and writable workspace was accepted")
	}
	files, err := restrictedFiles(RestrictedProfile{RuntimeRoot: linked, Workspace: t.TempDir()})
	closeRestrictedFiles(files)
	if err == nil {
		t.Fatal("symlink was accepted as a sandbox mount")
	}
}
