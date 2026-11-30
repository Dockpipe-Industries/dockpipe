//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

func TestChromiumLaunchFailsClosed(t *testing.T) {
	config := EngineConfig{
		ChromiumPath: "/usr/bin/true", BubblewrapPath: "/usr/bin/false", SocatPath: "/usr/bin/true",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	engine, err := StartEngine(ctx, config, func(context.Context) (net.Conn, error) {
		return nil, errors.New("unexpected Chromium egress dial")
	})
	if err == nil || engine != nil || !strings.Contains(err.Error(), "initialize isolated Chromium") {
		t.Fatalf("failed sandbox launch returned renderer=%v, error=%v", engine, err)
	}
	if ctx.Err() != nil {
		t.Fatal("renderer failed to detect sandbox process exit")
	}
}

func TestChromiumEgressBridgeUsesAuthorizedDial(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	egressDialed := make(chan net.Conn, 1)
	proxy, err := openRendererProxy(ctx, func(context.Context) (net.Conn, error) {
		peer, egress := net.Pipe()
		egressDialed <- egress

		return peer, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.close()

	socketInfo, err := os.Stat(proxy.socketPath)
	if err != nil {
		t.Fatal(err)
	}
	if socketInfo.Mode().Perm() != 0600 {
		t.Fatalf("got egress socket permissions %o", socketInfo.Mode().Perm())
	}

	client, err := (&net.Dialer{}).DialContext(ctx, "unix", proxy.socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var egress net.Conn
	select {
	case egress = <-egressDialed:
		defer egress.Close()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	deadline, _ := ctx.Deadline()
	_ = client.SetDeadline(deadline)
	_ = egress.SetDeadline(deadline)

	request := []byte("CONNECT example.test:443 HTTP/1.1\r\n\r\n")
	if _, err := client.Write(request); err != nil {
		t.Fatal(err)
	}

	received := make([]byte, len(request))
	if _, err := io.ReadFull(egress, received); err != nil || string(received) != string(request) {
		t.Fatalf("read %q across Chromium egress bridge: %v", received, err)
	}

	confirmation := []byte("HTTP/1.1 200 Connection established\r\n\r\n")
	go func() { _, _ = egress.Write(confirmation) }()
	received = make([]byte, len(confirmation))
	if _, err := io.ReadFull(client, received); err != nil || string(received) != string(confirmation) {
		t.Fatalf("read %q across Chromium egress bridge: %v", received, err)
	}
}

func TestChromiumSocketFilterExplicitlyDeniesIOUring(t *testing.T) {
	var raw []bpf.RawInstruction
	for _, instruction := range rendererSocketFilter() {
		raw = append(raw, bpf.RawInstruction{
			Op: instruction.Code, Jt: instruction.Jt, Jf: instruction.Jf, K: instruction.K,
		})
	}
	instructions, decoded := bpf.Disassemble(raw)
	if !decoded {
		t.Fatal("the socket filter could not be decoded")
	}
	vm, err := bpf.NewVM(instructions)
	if err != nil {
		t.Fatal(err)
	}

	// Evaluate the deployed filter itself when the host already denies io_uring.
	// The Go cBPF VM interprets word loads in network byte order.
	var data [64]byte
	auditArch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		auditArch = unix.AUDIT_ARCH_AARCH64
	}
	binary.BigEndian.PutUint32(data[4:], auditArch)
	binary.BigEndian.PutUint32(data[:4], unix.SYS_IO_URING_SETUP)

	result, err := vm.Run(data[:])
	want := uint32(unix.SECCOMP_RET_ERRNO) | uint32(unix.EPERM)
	if err != nil || uint32(result) != want {
		t.Fatalf("io_uring setup returned %#x, want %#x: %v", result, want, err)
	}
}

func TestChromiumSocketFilter(t *testing.T) {
	const helper = "DOCKPIPE_TEST_CHROMIUM_SOCKET_FILTER"
	if os.Getenv(helper) == "1" {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		// Zero entries cannot create a ring, and still expose host policy denial.
		_, _, baseline := unix.Syscall(unix.SYS_IO_URING_SETUP, 0, 0, 0)

		filter := rendererSocketFilter()
		program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0); err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(filter)

		allowed, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		_ = unix.Close(allowed)

		blocked, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0)
		if blocked != -1 || !errors.Is(err, unix.EPERM) {
			t.Fatalf("filter allowed socket family outside network namespace guarantees: %d, %v", blocked, err)
		}

		_, _, syscallErr := unix.Syscall(unix.SYS_IO_URING_SETUP, 0, 0, 0)
		if syscallErr != unix.EPERM {
			t.Fatalf("filter did not deny io_uring setup: %v", syscallErr)
		}
		if baseline == unix.EPERM {
			t.Skip("host already denied io_uring setup; the filter decision is covered by the cBPF VM test")
		}

		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	process := exec.CommandContext(ctx, os.Args[0], "-test.v", "-test.run=^TestChromiumSocketFilter$")
	process.Env = append(os.Environ(), helper+"=1")
	output, err := process.CombinedOutput()
	if err != nil {
		t.Fatalf("Chromium socket filter subprocess: %v\n%s", err, output)
	}

	if strings.Contains(string(output), "--- SKIP: TestChromiumSocketFilter ") {
		t.Skipf("Chromium socket filter subprocess:\n%s", output)
	}
}

func TestRendererDiagnosticsMarksDroppedOutput(t *testing.T) {
	var diagnostics rendererDiagnostics
	atLimit := strings.Repeat("x", rendererDiagnosticsLimit)
	if written, err := diagnostics.Write([]byte(atLimit)); err != nil || written != len(atLimit) {
		t.Fatalf("write diagnostics at limit: written %d, error %v", written, err)
	}
	if got := diagnostics.string(); got != atLimit {
		t.Fatal("diagnostics at the byte limit were truncated")
	}

	if written, err := diagnostics.Write([]byte("overflow")); err != nil || written != len("overflow") {
		t.Fatalf("write overflow diagnostics: written %d, error %v", written, err)
	}
	if got := diagnostics.string(); len(got) != rendererDiagnosticsLimit || !strings.HasSuffix(got, rendererDiagnosticsMarker) {
		t.Fatalf("diagnostics length %d; want %d bytes including the truncation marker", len(got), rendererDiagnosticsLimit)
	}
}
