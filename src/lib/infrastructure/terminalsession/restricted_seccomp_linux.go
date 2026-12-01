//go:build linux && (amd64 || arm64)

package terminalsession

import (
	"encoding/binary"
	"io"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func restrictedTerminalFilter() (*os.File, error) {
	fd, err := unix.MemfdCreate("dockpipe-terminal-seccomp", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	filter := os.NewFile(uintptr(fd), "dockpipe-terminal-seccomp")
	if err := binary.Write(filter, binary.NativeEndian, restrictedTerminalRules()); err != nil {
		_ = filter.Close()
		return nil, err
	}
	if _, err := filter.Seek(0, io.SeekStart); err != nil {
		_ = filter.Close()
		return nil, err
	}
	return filter, nil
}

func restrictedTerminalRules() []unix.SockFilter {
	const (
		load  = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equal = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		bits  = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
		ret   = unix.BPF_RET | unix.BPF_K
		deny  = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
		allow = unix.SECCOMP_RET_ALLOW
		newNS = unix.CLONE_NEWUSER | unix.CLONE_NEWNS | unix.CLONE_NEWNET | unix.CLONE_NEWPID |
			unix.CLONE_NEWIPC | unix.CLONE_NEWUTS | unix.CLONE_NEWCGROUP
	)
	arch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		arch = unix.AUDIT_ARCH_AARCH64
	}

	// Reject alternate syscall ABIs. In particular, pathname Unix sockets can
	// cross network namespaces, so isolation also denies socket creation and
	// connection, including io_uring. The workspace mount alone cannot do so.
	rules := []unix.SockFilter{
		{Code: load, K: 4}, {Code: equal, K: arch, Jt: 1}, {Code: ret, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: load, K: 0}, {Code: bits, K: 0x40000000, Jf: 1}, {Code: ret, K: deny},
	}
	for _, syscall := range []uint32{
		unix.SYS_SOCKET, unix.SYS_SOCKETPAIR, unix.SYS_CONNECT,
		unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
		unix.SYS_UNSHARE, unix.SYS_SETNS, unix.SYS_SETSID, unix.SYS_PTRACE,
		unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_PIDFD_GETFD,
	} {
		rules = append(rules, unix.SockFilter{Code: equal, K: syscall, Jf: 1}, unix.SockFilter{Code: ret, K: deny})
	}

	// clone3 stores its flags behind a userspace pointer. Returning ENOSYS
	// lets libc retry ordinary thread creation with the inspectable clone ABI.
	return append(rules,
		unix.SockFilter{Code: equal, K: unix.SYS_CLONE3, Jf: 1},
		unix.SockFilter{Code: ret, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		unix.SockFilter{Code: equal, K: unix.SYS_CLONE, Jf: 4},
		unix.SockFilter{Code: load, K: 16},
		unix.SockFilter{Code: bits, K: newNS, Jf: 1},
		unix.SockFilter{Code: ret, K: deny},
		unix.SockFilter{Code: ret, K: allow},
		unix.SockFilter{Code: equal, K: unix.SYS_IOCTL, Jf: 4},
		unix.SockFilter{Code: load, K: 24},
		unix.SockFilter{Code: equal, K: unix.TIOCSTI, Jt: 1},
		unix.SockFilter{Code: equal, K: unix.TIOCLINUX, Jf: 1},
		unix.SockFilter{Code: ret, K: deny},
		unix.SockFilter{Code: ret, K: allow},
	)
}
