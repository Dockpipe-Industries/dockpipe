package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type call struct {
	name string
	args []string
}

func withDockerSeams(t *testing.T) {
	t.Helper()
	oldExec := execCommandFn
	oldImageExec := dockerImageCommandFn
	oldGetwd := getwdDockerFn
	oldAbs := filepathAbsDocker
	oldStat := osStatDockerFn
	oldMkdir := mkdirAllDockerFn
	oldUID := getuidDockerFn
	oldGID := getgidDockerFn
	oldTTY := isTerminalDockerFn
	oldNow := timeNowDockerFn
	oldCommit := commitOnHostFn
	t.Cleanup(func() {
		execCommandFn = oldExec
		dockerImageCommandFn = oldImageExec
		getwdDockerFn = oldGetwd
		filepathAbsDocker = oldAbs
		osStatDockerFn = oldStat
		mkdirAllDockerFn = oldMkdir
		getuidDockerFn = oldUID
		getgidDockerFn = oldGID
		isTerminalDockerFn = oldTTY
		timeNowDockerFn = oldNow
		commitOnHostFn = oldCommit
	})
}

// TestRunContainerRequiresImage fails fast when Image is empty.
func TestRunContainerRequiresImage(t *testing.T) {
	rc, err := RunContainer(RunOpts{}, nil)
	if err == nil || rc != 1 {
		t.Fatalf("expected image required error, got rc=%d err=%v", rc, err)
	}
}

func TestRunContainerGetwdError(t *testing.T) {
	withDockerSeams(t)
	getwdDockerFn = func() (string, error) { return "", errors.New("getwd fail") }
	rc, err := RunContainer(RunOpts{Image: "img"}, nil)
	if err == nil || rc != 1 {
		t.Fatalf("expected getwd error, got rc=%d err=%v", rc, err)
	}
}

// TestRunContainerReinitNoTTYRequiresForce refuses destructive --reinit without a TTY unless --force.
func TestRunContainerReinitNoTTYRequiresForce(t *testing.T) {
	withDockerSeams(t)
	isTerminalDockerFn = func(fd int) bool { return false }
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		t.Fatalf("exec should not be called on no-TTY reinit check")
		return nil
	}
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:      "img",
		DataVolume: "dockpipe-data",
		Reinit:     true,
		Force:      false,
		Stdin:      in,
		Stdout:     out,
		Stderr:     errf,
	}, []string{"echo", "x"})
	if err == nil || !strings.Contains(err.Error(), "no TTY") || rc != 1 {
		t.Fatalf("expected no-TTY error, got rc=%d err=%v", rc, err)
	}
}

func TestRunContainerReinitForceLogsOperationResult(t *testing.T) {
	withDockerSeams(t)
	var mu sync.Mutex
	var calls []call
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		mu.Unlock()
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:      "img",
		DataVolume: "dockpipe-data",
		Reinit:     true,
		Force:      true,
		Stdin:      in,
		Stdout:     out,
		Stderr:     errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer reinit force failed rc=%d err=%v", rc, err)
	}
	mu.Lock()
	got := strings.Join(flattenCalls(calls), "\n")
	mu.Unlock()
	if !strings.Contains(got, "docker volume rm dockpipe-data") {
		t.Fatalf("expected docker volume rm call, got:\n%s", got)
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	for _, want := range []string{
		"unit=session.volume.reinit status=start confirm_mode=force volume=dockpipe-data",
		"unit=session.volume.reinit status=done duration_ms=",
		"result=reinitialized",
	} {
		if !strings.Contains(stderrText, want) {
			t.Fatalf("expected stderr to contain %q, got:\n%s", want, stderrText)
		}
	}
}

func TestRunContainerReinitPromptDeclineLogsAbortedResult(t *testing.T) {
	withDockerSeams(t)
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		t.Fatalf("exec should not be called when reinit prompt is declined")
		return nil
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	isTerminalDockerFn = func(fd int) bool { return true }
	in, err := os.CreateTemp(t.TempDir(), "in")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.WriteString("n\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:      "img",
		DataVolume: "dockpipe-data",
		Reinit:     true,
		Force:      false,
		Stdin:      in,
		Stdout:     out,
		Stderr:     errf,
	}, []string{"echo", "ok"})
	if err == nil || !strings.Contains(err.Error(), "aborted") || rc != 1 {
		t.Fatalf("expected aborted reinit, got rc=%d err=%v", rc, err)
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	if !strings.Contains(stderrText, "unit=session.volume.reinit status=done duration_ms=0 confirm_mode=prompt result=aborted skip_reason=user_declined volume=dockpipe-data") {
		t.Fatalf("expected aborted reinit result, got:\n%s", stderrText)
	}
}

// TestRunContainerDetachBuildsDockerRun exercises detached mode: chown helper (Unix), docker run -d, mounts and env.
func TestRunContainerDetachBuildsDockerRun(t *testing.T) {
	withDockerSeams(t)
	var mu sync.Mutex
	var calls []call
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		mu.Unlock()
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	mkdirAllDockerFn = func(path string, perm os.FileMode) error { return nil }
	getuidDockerFn = func() int { return 1000 }
	getgidDockerFn = func() int { return 1000 }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:       "img",
		Detach:      true,
		WorkdirHost: "/tmp/wd",
		DataDir:     "/tmp/data",
		ExtraMounts: []string{" /h:/c ", ""},
		ExtraEnv:    []string{" A=B ", ""},
		Stdin:       in,
		Stdout:      out,
		Stderr:      errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer detach failed rc=%d err=%v", rc, err)
	}

	mu.Lock()
	defer mu.Unlock()
	wantMin := 2
	if runtime.GOOS == "windows" {
		// Chown helper docker run is skipped on Windows (no meaningful host uid/gid).
		wantMin = 1
	}
	if len(calls) < wantMin {
		t.Fatalf("expected at least %d docker calls, got %#v", wantMin, calls)
	}
	if runtime.GOOS != "windows" {
		ch := calls[0]
		chJoined := strings.Join(ch.args, " ")
		if !isDockerCommandName(ch.name) || !strings.Contains(chJoined, "chown") {
			t.Fatalf("expected first call to be chown docker run, got %s %v", ch.name, ch.args)
		}
	}
	last := calls[len(calls)-1]
	joined := strings.Join(last.args, " ")
	if !isDockerCommandName(last.name) || !strings.Contains(joined, "-d --rm") || !strings.Contains(joined, "img echo ok") {
		t.Fatalf("unexpected detach docker args: %s %s", last.name, joined)
	}
	if runtime.GOOS == "windows" {
		if strings.Contains(joined, "-u ") {
			t.Fatalf("expected no -u on Windows detach run by default (set DOCKPIPE_WINDOWS_CONTAINER_USER to opt in), got %s", joined)
		}
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	for _, want := range []string{
		"unit=run.container.start status=start image=img mode=detach",
		"unit=run.container.start status=done duration_ms=",
	} {
		if !strings.Contains(stderrText, want) {
			t.Fatalf("expected stderr to contain %q, got:\n%s", want, stderrText)
		}
	}
}

func TestRunContainerAppliesSecurityFlags(t *testing.T) {
	withDockerSeams(t)
	var mu sync.Mutex
	var calls []call
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		mu.Unlock()
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	mkdirAllDockerFn = func(path string, perm os.FileMode) error { return nil }
	getuidDockerFn = func() int { return 1000 }
	getgidDockerFn = func() int { return 1000 }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:          "img",
		WorkdirHost:    "/tmp/wd",
		ContainerUser:  "0:0",
		ReadOnlyRootFS: true,
		TmpfsPaths:     []string{"/tmp", "/var/tmp"},
		SecurityOpt:    []string{"no-new-privileges"},
		CapDrop:        []string{"ALL"},
		CapAdd:         []string{"NET_BIND_SERVICE"},
		PIDLimit:       64,
		CPULimit:       "2",
		MemoryLimit:    "1g",
		Stdin:          in,
		Stdout:         out,
		Stderr:         errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer failed rc=%d err=%v", rc, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) == 0 {
		t.Fatal("expected docker run call")
	}
	joined := ""
	for _, c := range calls {
		if isDockerCommandName(c.name) && len(c.args) > 0 && c.args[0] == "run" {
			joined = strings.Join(c.args, " ")
			break
		}
	}
	if joined == "" {
		t.Fatalf("expected docker run call, got %#v", calls)
	}
	for _, want := range []string{
		"-u 0:0",
		"--read-only",
		"--tmpfs /tmp",
		"--tmpfs /var/tmp",
		"--security-opt no-new-privileges",
		"--cap-drop ALL",
		"--cap-add NET_BIND_SERVICE",
		"--pids-limit 64",
		"--cpus 2",
		"--memory 1g",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected docker args to contain %q, got %s", want, joined)
		}
	}
}

// TestRunContainerAttachedExitCodeTriggersLogsAndRm on non-zero exit runs docker logs and rm for the container.
func TestRunContainerAttachedExitCodeTriggersLogsAndRm(t *testing.T) {
	withDockerSeams(t)
	var mu sync.Mutex
	var calls []call
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		mu.Unlock()
		if len(args) > 0 && args[0] == "run" {
			return helperExitCommand(7)
		}
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:  "img",
		Stdin:  in,
		Stdout: out,
		Stderr: errf,
	}, []string{"false"})
	if err != nil {
		t.Fatalf("expected nil error with non-zero rc, got %v", err)
	}
	if rc != 7 {
		t.Fatalf("expected rc 7, got %d", rc)
	}
	mu.Lock()
	defer mu.Unlock()
	got := strings.Join(flattenCalls(calls), "\n")
	if !strings.Contains(got, "docker logs") || !strings.Contains(got, "docker rm") {
		t.Fatalf("expected logs and rm calls, got:\n%s", got)
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	for _, want := range []string{
		"unit=run.container.start status=start",
		"image=img mode=attach",
		"unit=run.container.start status=fail duration_ms=",
		`error="exit status 7"`,
	} {
		if !strings.Contains(stderrText, want) {
			t.Fatalf("expected stderr to contain %q, got:\n%s", want, stderrText)
		}
	}
}

// TestRunContainerAttachedCallsCommitOnHost invokes commit-on-host after a successful attached run when requested.
func TestRunContainerAttachedCallsCommitOnHost(t *testing.T) {
	withDockerSeams(t)
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	called := false
	wantWorkdir := "/tmp/wd"
	commitOnHostFn = func(workdir, message, bundleOut string, bundleAll bool) (HostCommitResult, error) {
		called = true
		if workdir != wantWorkdir || message != "m" || bundleOut != "b.bundle" || bundleAll {
			t.Fatalf("unexpected commit args: %q %q %q bundleAll=%v", workdir, message, bundleOut, bundleAll)
		}
		// Exercise successful logging with a nonzero elapsed duration.
		time.Sleep(5 * time.Millisecond)
		return HostCommitResult{Result: "committed", BundleOut: bundleOut}, nil
	}
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:         "img",
		WorkdirHost:   "/tmp/wd",
		CommitOnHost:  true,
		CommitMessage: "m",
		BundleOut:     "b.bundle",
		Stdin:         in,
		Stdout:        out,
		Stderr:        errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer attached failed rc=%d err=%v", rc, err)
	}
	if !called {
		t.Fatal("expected CommitOnHost to be called")
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	start := "unit=run.host_commit status=start bundle_out=b.bundle workspace=/tmp/wd"
	if !strings.Contains(stderrText, start) {
		t.Fatalf("expected stderr to contain %q, got:\n%s", start, stderrText)
	}
	completion := regexp.MustCompile(`unit=run\.host_commit status=done duration_ms=[0-9]+ bundle_out=b\.bundle result=committed workspace=/tmp/wd`)
	if !completion.MatchString(stderrText) {
		t.Fatalf("expected successful host commit with a nonnegative duration, got:\n%s", stderrText)
	}
}

func TestRunContainerRewritesMntWorkdirForWindowsDockerHost(t *testing.T) {
	withDockerSeams(t)
	t.Setenv("DOCKER_HOST", "npipe:////./pipe/docker_engine")
	var gotRun []string
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		if isDockerCommandName(name) && len(args) > 0 && args[0] == "run" && gotRun == nil {
			gotRun = append([]string(nil), args...)
		}
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:       "img",
		WorkdirHost: "/mnt/c/Source/dockpipe",
		Stdin:       in,
		Stdout:      out,
		Stderr:      errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer failed rc=%d err=%v", rc, err)
	}
	if len(gotRun) == 0 {
		t.Fatal("expected docker run call")
	}
	joined := strings.Join(gotRun, " ")
	if !strings.Contains(joined, `-v C:\Source\dockpipe:/work`) {
		t.Fatalf("expected rewritten Windows host mount, got %s", joined)
	}
}

func TestRunContainerWorkspaceVolumeSyncsAroundRun(t *testing.T) {
	withDockerSeams(t)
	var mu sync.Mutex
	var calls []call
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		mu.Unlock()
		return helperExitCommand(0)
	}
	repo := initGitSessionTestRepo(t)
	getwdDockerFn = func() (string, error) { return repo, nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = os.Stat
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:         "img",
		WorkdirHost:   repo,
		WorkdirVolume: "dockpipe-ws-demo",
		Stdin:         in,
		Stdout:        out,
		Stderr:        errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer failed rc=%d err=%v", rc, err)
	}
	if err := errf.Close(); err != nil {
		t.Fatalf("close stderr capture: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	got := strings.Join(flattenCalls(calls), "\n")
	if strings.Count(got, "docker run") < 3 {
		t.Fatalf("expected sync-in, main run, and sync-out docker run calls, got:\n%s", got)
	}
	seedPath := strings.Contains(got, "--name dockpipe-helper-session-volume-seed-") &&
		strings.Contains(got, "--label com.dockpipe.helper.unit=session.volume.seed") &&
		strings.Contains(got, "git clone /dockpipe-sync-src /dockpipe-sync-dst") &&
		strings.Contains(got, "git -C /dockpipe-sync-dst fetch --prune dockpipe-host")
	tarPath := strings.Contains(got, "--name dockpipe-helper-session-volume-sync-in-") &&
		strings.Contains(got, "--label com.dockpipe.helper.unit=session.volume.sync_in") &&
		strings.Contains(got, "cd /dockpipe-sync-src && tar --exclude=.git --exclude=bin/.dockpipe --exclude=.dorkpipe -cf - . | tar xf - -C /dockpipe-sync-dst")
	if !seedPath && !tarPath {
		t.Fatalf("expected either git-seed or tar sync-in helper bootstrap path, got:\n%s", got)
	}
	if !strings.Contains(got, "--label com.dockpipe.helper=1") || !strings.Contains(got, "--label com.dockpipe.helper.unit=session.volume.sync_out") || !strings.Contains(got, "--name dockpipe-helper-session-volume-sync-out-") {
		t.Fatalf("expected helper labels on workspace sync-out container, got:\n%s", got)
	}
	if !strings.Contains(got, "dockpipe-ws-demo:/work") {
		t.Fatalf("expected main run to mount workspace volume at /work, got:\n%s", got)
	}
	if !strings.Contains(got, repo+":/dockpipe-sync-src:ro") || !strings.Contains(got, "dockpipe-ws-demo:/dockpipe-sync-dst") {
		t.Fatalf("expected host to volume bootstrap call, got:\n%s", got)
	}
	if strings.Count(got, "--entrypoint sh") < 2 {
		t.Fatalf("expected helper sync containers to force sh entrypoint, got:\n%s", got)
	}
	if !strings.Contains(got, "dockpipe-ws-demo:/dockpipe-sync-src") || !strings.Contains(got, repo+":/dockpipe-sync-dst") {
		t.Fatalf("expected volume to host patch apply call, got:\n%s", got)
	}
	gitSyncOut := strings.Contains(got, "git -C /dockpipe-sync-src diff --cached --binary | git -C /dockpipe-sync-dst apply --whitespace=nowarn -")
	tarSyncOut := strings.Contains(got, "--label com.dockpipe.helper.unit=session.volume.sync_out") &&
		strings.Contains(got, "cd /dockpipe-sync-src && tar --exclude=.git --exclude=bin/.dockpipe --exclude=.dorkpipe -cf - . | tar xf - -C /dockpipe-sync-dst")
	if !gitSyncOut && !tarSyncOut {
		t.Fatalf("expected either git patch apply or tar sync-back script, got:\n%s", got)
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	for _, want := range []string{
		"unit=session.volume.sync_in status=start volume=dockpipe-ws-demo",
		"unit=session.volume.sync_in status=done duration_ms=",
		"unit=session.volume.sync_out status=start volume=dockpipe-ws-demo",
		"unit=session.volume.sync_out status=done duration_ms=",
	} {
		if !strings.Contains(stderrText, want) {
			t.Fatalf("expected stderr to contain %q, got:\n%s", want, stderrText)
		}
	}
}

func TestRunContainerWorkspaceVolumeUsesTarSyncForGitWorktree(t *testing.T) {
	withDockerSeams(t)
	var mu sync.Mutex
	var calls []call
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		mu.Unlock()
		return helperExitCommand(0)
	}
	repo := initGitSessionTestRepo(t)
	session, err := CreateSessionBranch(GitSessionRequest{
		WorkspaceID:  "demo",
		SourceDir:    repo,
		Mode:         "managed",
		Storage:      "worktree",
		BranchPrefix: "ai",
		SessionID:    "volume-worktree-test",
	})
	if err != nil {
		t.Fatalf("CreateSessionBranch: %v", err)
	}
	t.Cleanup(func() {
		gitRemoveWorktree(t, repo, session.Storage.Workspace)
	})
	getwdDockerFn = func() (string, error) { return session.Storage.Workspace, nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = os.Stat
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:         "img",
		WorkdirHost:   session.Storage.Workspace,
		WorkdirVolume: "dockpipe-ws-worktree-demo",
		Stdin:         in,
		Stdout:        out,
		Stderr:        errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer failed rc=%d err=%v", rc, err)
	}

	mu.Lock()
	defer mu.Unlock()
	got := strings.Join(flattenCalls(calls), "\n")
	if strings.Contains(got, "git clone /dockpipe-sync-src /dockpipe-sync-dst") || strings.Contains(got, "git -C /dockpipe-sync-src diff --cached --binary | git -C /dockpipe-sync-dst apply --whitespace=nowarn -") {
		t.Fatalf("expected worktree-backed volume sync to avoid git metadata helper flow, got:\n%s", got)
	}
	if strings.Count(got, "tar --exclude=.git --exclude=bin/.dockpipe --exclude=.dorkpipe -cf - . | tar xf - -C /dockpipe-sync-dst") < 2 {
		t.Fatalf("expected tar sync with .git exclusion for worktree-backed volume sync, got:\n%s", got)
	}
}

func TestRunContainerWorkspaceVolumeSkipsSyncWhenAuthoritative(t *testing.T) {
	withDockerSeams(t)
	var mu sync.Mutex
	var calls []call
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		mu.Lock()
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		mu.Unlock()
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = os.Stat
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:                   "img",
		WorkdirHost:             "/tmp/wd",
		WorkdirVolume:           "dockpipe-ws-authoritative",
		SkipVolumeWorkspaceSync: true,
		Stdin:                   in,
		Stdout:                  out,
		Stderr:                  errf,
	}, []string{"echo", "ok"})
	if err != nil || rc != 0 {
		t.Fatalf("RunContainer failed rc=%d err=%v", rc, err)
	}
	mu.Lock()
	defer mu.Unlock()
	got := strings.Join(flattenCalls(calls), "\n")
	if strings.Count(got, "docker run") != 1 {
		t.Fatalf("expected only the main docker run call, got:\n%s", got)
	}
	if !strings.Contains(got, "dockpipe-ws-authoritative:/work") {
		t.Fatalf("expected authoritative volume mount at /work, got:\n%s", got)
	}
	if strings.Contains(got, "/dockpipe-sync-src") || strings.Contains(got, "/dockpipe-sync-dst") {
		t.Fatalf("expected no workspace sync helper calls, got:\n%s", got)
	}
}

// TestRunContainerAttachedSkipsCommitOnNonZero does not invoke CommitOnHost when the container exits with an error.
func TestRunContainerAttachedSkipsCommitOnNonZero(t *testing.T) {
	withDockerSeams(t)
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		// docker run ... → failure; docker logs / rm still run
		if isDockerCommandName(name) && len(args) > 0 && args[0] == "run" {
			return helperExitCommand(3)
		}
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	called := false
	commitOnHostFn = func(workdir, message, bundleOut string, bundleAll bool) (HostCommitResult, error) {
		called = true
		return HostCommitResult{Result: "committed"}, nil
	}
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:        "img",
		WorkdirHost:  "/tmp/wd",
		CommitOnHost: true,
		Stdin:        in,
		Stdout:       out,
		Stderr:       errf,
	}, []string{"false"})
	if err != nil {
		t.Fatalf("RunContainer: %v", err)
	}
	if rc != 3 {
		t.Fatalf("expected rc 3, got %d", rc)
	}
	if called {
		t.Fatal("expected CommitOnHost to be skipped on container failure")
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	if !strings.Contains(stderrText, "unit=run.host_commit status=done duration_ms=0 exit_code=3 result=skipped skip_reason=container_exit_non_zero") {
		t.Fatalf("expected skip commit operation result, got:\n%s", stderrText)
	}
}

func TestRunContainerFailureHintsUseOperationResults(t *testing.T) {
	withDockerSeams(t)
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		if isDockerCommandName(name) && len(args) > 0 && args[0] == "run" {
			return helperOutputCommand(7, "", "permission denied while mounting /work")
		}
		return helperExitCommand(0)
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	filepathAbsDocker = func(path string) (string, error) { return path, nil }
	osStatDockerFn = func(name string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	isTerminalDockerFn = func(fd int) bool { return false }
	timeNowDockerFn = func() time.Time { return time.Unix(1000, 0) }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:  "img",
		Stdin:  in,
		Stdout: out,
		Stderr: errf,
	}, []string{"false"})
	if err != nil {
		t.Fatalf("expected nil error with non-zero rc, got %v", err)
	}
	if rc != 7 {
		t.Fatalf("expected rc 7, got %d", rc)
	}
	stderrBytes, readErr := os.ReadFile(errf.Name())
	if readErr != nil {
		t.Fatalf("read stderr capture: %v", readErr)
	}
	stderrText := string(stderrBytes)
	if !strings.Contains(stderrText, "unit=run.container.hint status=done duration_ms=0 category=mount docs=docs/runtime/wsl-windows.md hint=bind_mount_permissions") {
		t.Fatalf("expected structured mount hint, got:\n%s", stderrText)
	}
}

// TestRunContainerActionAbsError fails when the action script path cannot be made absolute.
func TestRunContainerActionAbsError(t *testing.T) {
	withDockerSeams(t)
	filepathAbsDocker = func(path string) (string, error) {
		if path == "bad-action.sh" {
			return "", errors.New("abs fail")
		}
		return path, nil
	}
	getwdDockerFn = func() (string, error) { return "/tmp/wd", nil }
	isTerminalDockerFn = func(fd int) bool { return false }
	in, _ := os.CreateTemp(t.TempDir(), "in")
	out, _ := os.CreateTemp(t.TempDir(), "out")
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer in.Close()
	defer out.Close()
	defer errf.Close()

	rc, err := RunContainer(RunOpts{
		Image:      "img",
		ActionPath: "bad-action.sh",
		Stdin:      in,
		Stdout:     out,
		Stderr:     errf,
	}, []string{"echo", "x"})
	if err == nil || rc != 1 {
		t.Fatalf("expected action abs error, got rc=%d err=%v", rc, err)
	}
}

// DockerBuild executes the selected recipe without inferring image dependencies.
func TestDockerBuildPaths(t *testing.T) {
	withDockerSeams(t)
	fakeDocker := filepath.Join(t.TempDir(), "docker.exe")
	if err := os.WriteFile(fakeDocker, nil, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKPIPE_DOCKER_BIN", fakeDocker)
	var calls []call
	dockerImageCommandFn = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		return helperExitCommandContext(ctx, 0)
	}
	wantDocker := fakeDocker
	if err := DockerBuild("dockpipe-dev:0.6.0", "/selected/image", "/selected/context"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("selected recipe triggered hidden dependency commands: %+v", calls)
	}
	wantArgs := []string{"build", "-q", "-t", "dockpipe-dev:0.6.0", "-f", filepath.Join("/selected/image", "Dockerfile"), "/selected/context"}
	if calls[0].name != wantDocker || !slices.Equal(calls[0].args, wantArgs) {
		t.Fatalf("unexpected build command: %+v; want %s %q", calls[0], wantDocker, wantArgs)
	}
}

func TestDockerBuildUsesConfiguredDockerBinary(t *testing.T) {
	withDockerSeams(t)
	fakeDocker := filepath.Join(t.TempDir(), "docker-test.exe")
	if err := os.WriteFile(fakeDocker, nil, 0o755); err != nil {
		t.Fatalf("write fake docker: %v", err)
	}
	t.Setenv("DOCKPIPE_DOCKER_BIN", fakeDocker)
	var calls []call
	dockerImageCommandFn = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls = append(calls, call{name: name, args: append([]string(nil), args...)})
		return helperExitCommandContext(ctx, 0)
	}
	if err := DockerBuild("ubuntu:latest", "/repo/templates/core/assets/images/dev", "/repo"); err != nil {
		t.Fatalf("DockerBuild failed: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("expected one docker call, got %#v", calls)
	}
	if calls[0].name != fakeDocker {
		t.Fatalf("expected configured docker binary %q, got %q", fakeDocker, calls[0].name)
	}
}

func TestDockerBuildEnvEnablesBuildKitByDefault(t *testing.T) {
	got := dockerBuildEnv([]string{"PATH=/usr/bin"}, "docker")
	if !containsEnv(got, "DOCKER_BUILDKIT=1") {
		t.Fatalf("expected DOCKER_BUILDKIT=1, got %#v", got)
	}
	got = dockerBuildEnv([]string{"DOCKER_BUILDKIT=0"}, "docker")
	if len(got) != 1 || got[0] != "DOCKER_BUILDKIT=0" {
		t.Fatalf("expected existing DOCKER_BUILDKIT to be preserved, got %#v", got)
	}
}

func TestDockerCommandEnvPrependsDockerBinaryDir(t *testing.T) {
	dockerCmd := filepath.Join(t.TempDir(), "docker")
	got := dockerCommandEnv([]string{"PATH=/usr/bin"}, dockerCmd)
	want := filepath.Dir(dockerCmd) + string(os.PathListSeparator) + "/usr/bin"
	if !containsEnv(got, "PATH="+want) {
		t.Fatalf("expected PATH to include docker binary dir, got %#v", got)
	}
}

func TestDockerCommandEnvFiltersListenerCredentials(t *testing.T) {
	env := []string{
		"DOCKPIPE_API_TOKEN=example",
		"dockpipe_api_operator_token=example",
		"DOCKPIPE_MCP_TOKEN=example",
		"DOCKPIPE_MCP_OPERATOR_TOKEN=example",
		"DOCKPIPE_API_TOKEN_FILE=/configured/path",
	}
	got := dockerCommandEnv(env, "docker")
	if len(got) != 1 || got[0] != env[4] {
		t.Fatal("Docker received unexpected listener environment variables")
	}
}

func TestDockerEnvironmentPreservesEndpointSelection(t *testing.T) {
	dockerCmd := filepath.Join(t.TempDir(), "docker")
	settings := []string{
		"DOCKER_CONTEXT=selected-profile",
		"DOCKER_HOST=unix:///custom/engine.sock",
		"DOCKER_CONFIG=/custom docker config",
		"DOCKER_TLS_VERIFY=1",
		"DOCKER_CERT_PATH=/custom certificates",
	}
	for name, makeEnv := range map[string]func([]string, string) []string{
		"command": dockerCommandEnv,
		"build":   dockerBuildEnv,
	} {
		t.Run(name, func(t *testing.T) {
			env := append([]string{"PATH=/usr/bin"}, settings...)
			got := makeEnv(env, dockerCmd)
			for _, setting := range settings {
				if !containsEnv(got, setting) {
					t.Fatalf("endpoint setting %q lost in %#v", setting, got)
				}
			}
		})
	}
}

func containsEnv(env []string, want string) bool {
	for _, entry := range env {
		if entry == want {
			return true
		}
	}
	return false
}

func flattenCalls(calls []call) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		name := c.name
		if isDockerCommandName(name) {
			name = "docker"
		}
		out = append(out, name+" "+strings.Join(c.args, " "))
	}
	return out
}

func isDockerCommandName(name string) bool {
	base := strings.ToLower(filepath.Base(name))
	return base == "docker" || base == "docker.exe"
}

func helperExitCommand(code int) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=TestDockerHelperProcess", "--", "DOCKPIPE_DOCKER_HELPER_EXIT", strconv.Itoa(code))
	cmd.Env = append(os.Environ(), fmt.Sprintf("GO_WANT_DOCKER_HELPER_PROCESS=%d", code))
	return cmd
}

func helperOutputCommand(code int, stdoutText, stderrText string) *exec.Cmd {
	cmd := exec.Command(
		os.Args[0],
		"-test.run=TestDockerHelperProcess",
		"--",
		"DOCKPIPE_DOCKER_HELPER_EXIT",
		strconv.Itoa(code),
		stdoutText,
		stderrText,
	)
	cmd.Env = append(os.Environ(), fmt.Sprintf("GO_WANT_DOCKER_HELPER_PROCESS=%d", code))
	return cmd
}

func TestDockerHelperProcess(t *testing.T) {
	code := strings.TrimSpace(os.Getenv("GO_WANT_DOCKER_HELPER_PROCESS"))
	if code == "" {
		for i := 0; i+1 < len(os.Args); i++ {
			if os.Args[i] == "DOCKPIPE_DOCKER_HELPER_EXIT" {
				code = strings.TrimSpace(os.Args[i+1])
				break
			}
		}
	}
	if code == "" {
		return
	}
	stdoutText := os.Getenv("GO_WANT_DOCKER_HELPER_STDOUT")
	stderrText := os.Getenv("GO_WANT_DOCKER_HELPER_STDERR")
	for i := 0; i < len(os.Args); i++ {
		if os.Args[i] != "DOCKPIPE_DOCKER_HELPER_EXIT" {
			continue
		}
		if i+2 < len(os.Args) {
			stdoutText = os.Args[i+2]
		}
		if i+3 < len(os.Args) {
			stderrText = os.Args[i+3]
		}
		break
	}
	if stdoutText != "" {
		fmt.Fprint(os.Stdout, stdoutText)
	}
	if stderrText != "" {
		fmt.Fprint(os.Stderr, stderrText)
	}
	if n, err := strconv.Atoi(code); err == nil {
		os.Exit(n)
	}
	os.Exit(1)
}

func helperExitCommandContext(ctx context.Context, code int) *exec.Cmd {
	fixture := helperExitCommand(code)
	command := exec.CommandContext(ctx, fixture.Path, fixture.Args[1:]...)
	command.Env = fixture.Env
	return command
}
