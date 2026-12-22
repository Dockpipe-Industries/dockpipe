package infrastructure

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"dockpipe/src/lib/domain/invocation"
	"dockpipe/src/lib/domain/workflow"
)

func TestTrustedExecutableAdmission(t *testing.T) {
	spec := workflow.TrustedExecutable{PathEnv: "TEST_TOOL", SHA256Env: "TEST_PIN", Args: []string{"first"}}
	path := filepath.Join(t.TempDir(), "absent")
	digest := strings.Repeat("a", 64)
	t.Setenv(spec.PathEnv, path)
	t.Setenv(spec.SHA256Env, digest)
	env := []string{"TEST_TOOL=" + path, "TEST_PIN=" + digest}
	denied := errors.New("denied")
	var previous string
	admission := NativeExecutionAdmission{Authorize: func(_ context.Context, binding invocation.Binding) error {
		if binding.Contract.Capability != "executable" || len(binding.Digest) != 64 || previous == binding.Digest {
			t.Fatal("expected distinct argument-bound authorization")
		}
		previous = binding.Digest
		return denied
	}}
	for _, value := range []string{"first", "second"} {
		spec.Args[0] = value
		if err := RunTrustedExecutable(admission, spec, env); !errors.Is(err, denied) {
			t.Fatalf("denial before file lookup: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunTrustedExecutable(NativeExecutionAdmission{Context: ctx}, spec, env); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	env[1] = "TEST_PIN=" + strings.Repeat("b", 64)
	if err := RunTrustedExecutable(admission, spec, env); err == nil || !strings.Contains(err.Error(), "override") {
		t.Fatal(err)
	}
}

func TestTrustedExecutableSnapshot(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tool")
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	data = data[:64]
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	call := trustedHostCall{path: path, digest: fmt.Sprintf("%x", sha256.Sum256(data))}
	snapshot := filepath.Join(root, "snapshot")
	if err := call.snapshot(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	changed := slices.Clone(data)
	changed[32] ^= 1
	if err := os.WriteFile(path, changed, 0700); err != nil {
		t.Fatal(err)
	}
	captured, err := os.ReadFile(snapshot)
	if err != nil || string(captured) != string(data) {
		t.Fatal("source change affected snapshot")
	}
	if err := call.snapshot(t.Context(), filepath.Join(root, "wrong")); err == nil {
		t.Fatal("accepted changed input")
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "link")
		if err := os.Symlink(snapshot, link); err != nil {
			t.Fatal(err)
		}
		call.path = link
		if err := call.snapshot(t.Context(), filepath.Join(root, "linked")); err == nil {
			t.Fatal("accepted symlink")
		}
	}
}

// The copy loop checks cancellation before reading. Use that boundary to
// change the source in place without racing a goroutine against the filesystem.
type beforeSnapshotReadContext struct {
	context.Context
	beforeRead func()
}

func (ctx beforeSnapshotReadContext) Err() error {
	ctx.beforeRead()
	return ctx.Context.Err()
}

func TestTrustedExecutableChecksCopiedHeader(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the open source handle denies writes on Windows")
	}

	root := t.TempDir()
	path := filepath.Join(root, "tool")
	original := []byte("\x7fELF")
	if runtime.GOOS == "darwin" {
		original = []byte("\xcf\xfa\xed\xfe")
	}

	if err := os.WriteFile(path, original, 0700); err != nil {
		t.Fatal(err)
	}

	replacement := []byte("text")
	call := trustedHostCall{path: path, digest: fmt.Sprintf("%x", sha256.Sum256(replacement))}
	ctx := beforeSnapshotReadContext{
		Context: t.Context(),
		beforeRead: sync.OnceFunc(func() {
			if err := os.WriteFile(path, replacement, 0700); err != nil {
				t.Fatal(err)
			}
		}),
	}

	err := call.snapshot(ctx, filepath.Join(root, "snapshot"))
	if err == nil || !strings.Contains(err.Error(), "native program") {
		t.Fatalf("expected rejection of the copied header, got %v", err)
	}
}

func TestTrustedExecutableRefusesScript(t *testing.T) {
	root := t.TempDir()
	script := []byte("#!/bin/sh\nexit 0\n")
	path := filepath.Join(root, "script")
	if err := os.WriteFile(path, script, 0700); err != nil {
		t.Fatal(err)
	}
	call := trustedHostCall{path: path, digest: fmt.Sprintf("%x", sha256.Sum256(script))}
	if err := call.snapshot(t.Context(), filepath.Join(root, "snapshot")); err == nil || !strings.Contains(err.Error(), "native program") {
		t.Fatalf("expected script rejection, got %v", err)
	}
}

func TestTrustedExecutableRequiresOperatorBindings(t *testing.T) {
	spec := workflow.TrustedExecutable{PathEnv: "TEST_TOOL", SHA256Env: "TEST_DIGEST"}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("0", 64)
	bindings := []string{"TEST_TOOL=" + path, "TEST_DIGEST=" + digest}
	t.Setenv(spec.PathEnv, "")
	t.Setenv(spec.SHA256Env, "")
	if err := RunTrustedExecutable(NativeExecutionAdmission{}, spec, bindings); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("accepted a path supplied only by the workflow: %v", err)
	}
	t.Setenv(spec.PathEnv, path)
	if err := RunTrustedExecutable(NativeExecutionAdmission{}, spec, bindings); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("accepted a digest supplied only by the workflow: %v", err)
	}
	t.Setenv(spec.SHA256Env, digest)
	if err := RunTrustedExecutable(NativeExecutionAdmission{}, spec, bindings); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected rejection before execution: %v", err)
	}
}

func TestTrustedExecutableRejectsShortHeader(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tool")
	data := []byte("MZ")
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}

	call := trustedHostCall{path: path, digest: fmt.Sprintf("%x", sha256.Sum256(data))}
	err := call.snapshot(t.Context(), filepath.Join(root, "snapshot"))
	if err == nil || !strings.Contains(err.Error(), "native program") {
		t.Fatalf("expected rejection of a truncated header, got %v", err)
	}
}
