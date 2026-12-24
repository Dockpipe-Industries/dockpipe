//go:build !windows

package remote

import "syscall"

const (
	dialConnectionRefused  = syscall.ECONNREFUSED
	dialConnectionReset    = syscall.ECONNRESET
	dialTimedOut           = syscall.ETIMEDOUT
	dialNetworkUnreachable = syscall.ENETUNREACH
	dialHostUnreachable    = syscall.EHOSTUNREACH
)
