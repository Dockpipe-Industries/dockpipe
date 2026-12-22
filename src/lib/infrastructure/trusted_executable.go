package infrastructure

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"dockpipe/src/lib/domain/invocation"
	"dockpipe/src/lib/domain/workflow"
	"dockpipe/src/lib/infrastructure/regularfile"
)

type trustedHostCall struct {
	path        string
	digest      string
	args        []string
	environment []string
}

// RunTrustedExecutable takes both trust bindings from the parent process.
// Workflow vars, outputs and control arguments cannot replace these inputs.
func RunTrustedExecutable(admission NativeExecutionAdmission, spec workflow.TrustedExecutable, env []string) error {
	input := trustedHostCall{
		path:        os.Getenv(spec.PathEnv),
		digest:      os.Getenv(spec.SHA256Env),
		args:        slices.Clone(spec.Args),
		environment: slices.Clone(env),
	}
	if !filepath.IsAbs(input.path) || filepath.Clean(input.path) != filepath.FromSlash(input.path) {
		return fmt.Errorf("trusted executable requires an absolute clean path in %s", spec.PathEnv)
	}
	decoded, err := hex.DecodeString(input.digest)
	if err != nil || len(decoded) != sha256.Size || strings.ToLower(input.digest) != input.digest {
		return fmt.Errorf("trusted executable requires a lowercase SHA-256 in %s", spec.SHA256Env)
	}
	if err := ValidateNativeExecutionStrings(input.args); err != nil {
		return err
	}
	if err := ValidateNativeExecutionEnvironment(env); err != nil {
		return err
	}
	for _, key := range []string{spec.PathEnv, spec.SHA256Env} {
		if envGet(env, key) != os.Getenv(key) {
			return fmt.Errorf("workflow cannot override trusted executable binding %s", key)
		}
	}

	_, err = invokeNativeExecution(admission, "executable", input, prepareTrustedHostCall)
	return err
}

func prepareTrustedHostCall(_ context.Context, call trustedHostCall) (invocation.Prepared[struct{}], error) {
	return invocation.Prepared[struct{}]{
		Digest: NativeExecutionDigest([]string{call.path, call.digest}, call.args, call.environment),
		Execute: func(ctx context.Context) (struct{}, error) {
			return struct{}{}, call.run(ctx)
		},
	}, nil
}

func (call trustedHostCall) run(parent context.Context) (result error) {
	ctx, stop := hostExecutionSignalContext(parent)
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}

	directory, err := os.MkdirTemp("", "dockpipe-native-")
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, os.RemoveAll(directory)) }()
	snapshot := filepath.Join(directory, "program")
	if runtime.GOOS == "windows" {
		snapshot += ".exe"
	}
	if err := call.snapshot(ctx, snapshot); err != nil {
		return err
	}

	command := exec.CommandContext(ctx, snapshot, call.args...)
	return runContextHostScriptProcess(ctx, call.path, command, call.environment)
}

// Only execute the private copy whose bytes were hashed. Reopening the source
// for execution would allow a replacement between verification and launch.
func (call trustedHostCall) snapshot(ctx context.Context, destination string) (result error) {
	const maxBytes = 64 << 20
	input, err := regularfile.Open(call.path)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if info.Size() < 1 || info.Size() > maxBytes || (runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0) {
		return errors.New("expected an executable file of at most 64 MiB")
	}

	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, output.Close()) }()

	if err := ctx.Err(); err != nil {
		return err
	}

	// Validate the same header bytes we write and hash, even if the
	// source changes in place while it is open.
	var header [4]byte
	if _, err := io.ReadFull(input, header[:]); err != nil || !nativeProgramHeader(header) {
		return errors.New("trusted executable must be a native program")
	}

	hash := sha256.New()
	writer := io.MultiWriter(output, hash)
	if _, err := writer.Write(header[:]); err != nil {
		return err
	}

	total := int64(len(header))
	buffer := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		count, readErr := input.Read(buffer)
		total += int64(count)
		if total > info.Size() {
			return errors.New("trusted executable changed while reading")
		}
		if _, err := writer.Write(buffer[:count]); err != nil {
			return err
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if total != info.Size() || hex.EncodeToString(hash.Sum(nil)) != call.digest {
		return errors.New("trusted executable SHA-256 mismatch")
	}
	return output.Chmod(0700)
}

// The OS loader validates architecture and format. Refuse script interpreters
// before the OS can dispatch an otherwise correctly pinned shebang file.
func nativeProgramHeader(header [4]byte) bool {
	switch runtime.GOOS {
	case "windows":
		return string(header[:2]) == "MZ"
	case "darwin":
		switch string(header[:]) {
		case "\xcf\xfa\xed\xfe", "\xfe\xed\xfa\xcf", "\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf":
			return true
		}
		return false
	default:
		return string(header[:]) == "\x7fELF"
	}
}
