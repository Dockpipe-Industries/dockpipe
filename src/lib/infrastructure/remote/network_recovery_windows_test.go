package remote

import (
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestTransientNetworkDialWinsock(t *testing.T) {
	for _, test := range []struct {
		name      string
		operation string
		cause     syscall.Errno
		want      bool
	}{
		{"refused", "dial", windows.WSAECONNREFUSED, true},
		{"reset", "dial", windows.WSAECONNRESET, true},
		{"timeout", "dial", windows.WSAETIMEDOUT, true},
		{"network unreachable", "dial", windows.WSAENETUNREACH, true},
		{"host unreachable", "dial", windows.WSAEHOSTUNREACH, true},
		{"access denied", "dial", windows.WSAEACCES, false},
		{"reset after dial", "read", windows.WSAECONNRESET, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			call := "connectex"
			if test.operation == "read" {
				call = "wsarecv"
			}

			err := &url.Error{Op: "Post", Err: &net.OpError{
				Op:  test.operation,
				Net: "tcp",
				Err: os.NewSyscallError(call, test.cause),
			}}

			if got := transientNetworkDial(err); got != test.want {
				t.Fatalf("transientNetworkDial(%v) = %v, want %v", err, got, test.want)
			}
		})
	}
}
