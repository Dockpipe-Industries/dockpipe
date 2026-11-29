//go:build linux && (amd64 || arm64)

package terminalsession

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const bubblewrap = "/usr/bin/bwrap"

// RestrictedProvider probes the exact worker-owned mount and filter plan before
// exposing a provider. Failure never changes the native host-shell provider.
func RestrictedProvider(ctx context.Context, restricted RestrictedProfile) (ProviderFactory, error) {
	if err := restricted.Validate(); err != nil {
		return nil, err
	}
	if err := verifyIsolator(); err != nil {
		return nil, err
	}

	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	files, err := restrictedFiles(restricted)
	if err != nil {
		return nil, errors.Join(ErrRestrictedUnavailable, err)
	}
	defer closeRestrictedFiles(files)
	checks := `test "$PWD" = /workspace && test -w "$HOME" && test -z "$SSH_AUTH_SOCK" && test -z "$DOCKER_HOST" && ` +
		`test ! -e /proc/self/fd/3 && test ! -e /proc/self/fd/4 && test ! -e /proc/self/fd/5`
	args := restricted.arguments("-c", checks)
	command := exec.CommandContext(probe, bubblewrap, args...)
	command.Dir = "/"
	command.Env = []string{}
	command.ExtraFiles = files
	if err := command.Run(); err != nil {
		return nil, errors.Join(ErrRestrictedUnavailable, err)
	}

	return func(ctx context.Context, _ Profile, size Size) (Backend, error) {
		if err := verifyIsolator(); err != nil {
			return nil, err
		}
		files, err := restrictedFiles(restricted)
		if err != nil {
			return nil, errors.Join(ErrRestrictedUnavailable, err)
		}
		defer closeRestrictedFiles(files)

		launch := Profile{Executable: bubblewrap, Dir: "/", Args: restricted.arguments("-i")}
		return startTerminalWithFiles(ctx, launch, size, files)
	}, nil
}

func verifyIsolator() error {
	if os.Geteuid() == 0 {
		return ErrRestrictedUnavailable
	}

	info, err := os.Lstat(bubblewrap)
	if err != nil {
		return errors.Join(ErrRestrictedUnavailable, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 ||
		info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || info.Mode().Perm()&0111 == 0 {
		return ErrRestrictedUnavailable
	}
	return nil
}

func restrictedFiles(profile RestrictedProfile) ([]*os.File, error) {
	files := make([]*os.File, 0, 3)
	for _, path := range []string{profile.RuntimeRoot, profile.Workspace} {
		fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
			Flags:   unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
		})
		if err != nil {
			closeRestrictedFiles(files)
			return nil, err
		}
		files = append(files, os.NewFile(uintptr(fd), path))
	}
	filter, err := restrictedTerminalFilter()
	if err != nil {
		closeRestrictedFiles(files)
		return nil, err
	}
	return append(files, filter), nil
}

func closeRestrictedFiles(files []*os.File) {
	for _, file := range files {
		_ = file.Close()
	}
}

func (profile RestrictedProfile) arguments(shellArgs ...string) []string {
	workspaceMount := "--ro-bind-fd"
	if profile.Writable {
		workspaceMount = "--bind-fd"
	}
	args := []string{
		"--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts",
		"--uid", "65534", "--gid", "65534", "--cap-drop", "ALL", "--die-with-parent",
		"--ro-bind-fd", "3", "/", workspaceMount, "4", "/workspace",
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/run", "--tmpfs", "/home",
		"--dir", "/tmp/dockpipe", "--chdir", "/workspace", "--clearenv", "--seccomp", "5",
		"--setenv", "HOME", "/tmp/dockpipe", "--setenv", "PATH", "/usr/bin:/bin",
		"--setenv", "TERM", "xterm-256color", "--setenv", "LANG", "C.UTF-8", "--", "/bin/sh",
	}
	return append(args, shellArgs...)
}
