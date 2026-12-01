//go:build linux && (amd64 || arm64)

package browserrender

import (
	"encoding/binary"
	"io"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func rendererSeccompFile() (*os.File, error) {
	// Bubblewrap reads native struct sock_filter records from this anonymous file
	// before handing the remaining descriptors to the private Chromium process.
	fd, err := unix.MemfdCreate("dockpipe-renderer-seccomp", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}

	filter := os.NewFile(uintptr(fd), "dockpipe-renderer-seccomp")
	if err := binary.Write(filter, binary.NativeEndian, rendererSocketFilter()); err != nil {
		_ = filter.Close()
		return nil, err
	}
	if _, err := filter.Seek(0, io.SeekStart); err != nil {
		_ = filter.Close()
		return nil, err
	}

	return filter, nil
}

func rendererSocketFilter() []unix.SockFilter {
	const (
		loadWord = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		jumpEq   = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		jumpSet  = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
		returnK  = unix.BPF_RET | unix.BPF_K
		// Offsets into struct seccomp_data for native little-endian Linux.
		syscallOffset = 0
		archOffset    = 4
		arg0Offset    = 16
		arg2Offset    = 32
	)

	auditArch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		auditArch = unix.AUDIT_ARCH_AARCH64
	}

	// The network namespace contains only loopback. Limit sockets to the
	// namespaced families we use, and forbid asynchronous socket creation by io_uring.
	// Reject other syscall ABIs before examining syscall numbers.
	return []unix.SockFilter{
		{Code: loadWord, K: archOffset},
		{Code: jumpEq, K: auditArch, Jt: 1},
		{Code: returnK, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: loadWord, K: syscallOffset},
		{Code: jumpSet, K: 0x40000000, Jt: 10},
		{Code: jumpEq, K: unix.SYS_IO_URING_SETUP, Jt: 9},
		{Code: jumpEq, K: unix.SYS_SOCKET, Jt: 1},
		{Code: jumpEq, K: unix.SYS_SOCKETPAIR, Jf: 8},
		{Code: loadWord, K: arg0Offset},
		{Code: jumpEq, K: unix.AF_UNIX, Jt: 6},
		{Code: jumpEq, K: unix.AF_INET, Jt: 5},
		{Code: jumpEq, K: unix.AF_INET6, Jt: 4},
		{Code: jumpEq, K: unix.AF_NETLINK, Jf: 2},
		{Code: loadWord, K: arg2Offset},
		{Code: jumpEq, K: unix.NETLINK_ROUTE, Jt: 1},
		{Code: returnK, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: returnK, K: unix.SECCOMP_RET_ALLOW},
	}
}
