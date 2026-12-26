package infrastructure

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"dockpipe/src/lib/infrastructure/process"
	"dockpipe/src/lib/model/managedenvironment"

	"golang.org/x/sys/unix"
)

func ReconcileCompose(ctx context.Context, project managedenvironment.ComposeProject, service, expected string, values map[string]string) error {
	if project.Worker != nil || project.Validate() != nil || !managedenvironment.ValidName(service) {
		return errors.New("reconciliation requires a local Linux Compose project")
	}

	docker, err := localDockerEnvironment(ctx, os.Environ())
	if err != nil {
		return errors.New("local Docker unavailable")
	}
	existing, err := docker.composeInventory(ctx, project)
	if err != nil {
		return err
	}
	id, err := ComposeServiceID(existing, service)
	if err != nil || id != expected {
		return errors.New("the Compose container changed during review")
	}

	var input bytes.Buffer
	defer func() { clear(input.Bytes()) }()
	if project.Secrets != nil {
		for _, name := range project.Secrets.Bindings {
			value, ok := values[name]
			if !ok || strings.ContainsAny(value, "'\\\r\n\x00") {
				return errors.New("missing binding or unsupported Compose env-file value")
			}
			input.WriteString(name + "='")
			input.WriteString(value)
			input.WriteString("'\n")
		}
	}

	args := []string{"--host", docker.endpoint, "compose", "--project-name", project.Project, "--env-file", "/dev/stdin"}
	for _, file := range project.Files {
		args = append(args, "--file", file)
	}
	args = append(args, "up", "--detach", "--no-deps", "--no-build", "--pull", "never", "--", service)

	command := exec.CommandContext(ctx, docker.executable, args...)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	// Compose reopens its env file while constructing the project. A
	// pipe cannot be reread. Keep the descriptor anonymous and immutable.
	fd, err := unix.MemfdCreate("compose-input", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return errors.New("cannot allocate Compose input")
	}
	file := os.NewFile(uintptr(fd), "compose-input")
	defer file.Close()
	if _, err := file.Write(input.Bytes()); err != nil {
		return errors.New("cannot populate Compose input")
	}
	seals := unix.F_SEAL_WRITE | unix.F_SEAL_GROW | unix.F_SEAL_SHRINK | unix.F_SEAL_SEAL
	if _, err := unix.FcntlInt(file.Fd(), unix.F_ADD_SEALS, seals); err != nil {
		return errors.New("cannot seal Compose input")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return errors.New("cannot rewind Compose input")
	}
	command.Stdin = file
	command.Stdout, command.Stderr = io.Discard, io.Discard
	command.WaitDelay = time.Second
	if err := process.RunWithScope(ctx, command); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("the Compose update failed; inspect status before retrying")
	}
	return nil
}
