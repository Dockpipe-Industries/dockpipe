//go:build !linux && !darwin && !windows

package remote

import (
	"context"
	"errors"
	"net"
)

var errOperatorSecurityTransport = errors.New("OS-authenticated remote security IPC is unavailable on this platform")

func operatorSecurityOwner() (securityOwner, error) {
	return securityOwner{}, errOperatorSecurityTransport
}

func lockOperatorSecurity(string) (func(), error) {
	return nil, errOperatorSecurityTransport
}

func finishOperatorSecurityResponse(context.Context) {}

func readOperatorSecurityResponse(net.Conn) ([]byte, error) {
	return nil, errOperatorSecurityTransport
}

func listenOperatorSecurity(string) (net.Listener, error) {
	return nil, errOperatorSecurityTransport
}

func dialOperatorSecurity(context.Context, string) (net.Conn, error) {
	return nil, errOperatorSecurityTransport
}

func operatorSecurityPeerPID(net.Conn, bool) (int, func(), error) {
	return 0, nil, errOperatorSecurityTransport
}
