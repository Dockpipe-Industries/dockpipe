package remote

import "golang.org/x/sys/windows"

// ConnectEx returns Winsock codes, distinct from Go’s synthetic POSIX errors.
const (
	dialConnectionRefused  = windows.WSAECONNREFUSED
	dialConnectionReset    = windows.WSAECONNRESET
	dialTimedOut           = windows.WSAETIMEDOUT
	dialNetworkUnreachable = windows.WSAENETUNREACH
	dialHostUnreachable    = windows.WSAEHOSTUNREACH
)
