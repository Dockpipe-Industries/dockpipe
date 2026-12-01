//go:build linux || darwin

package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func operatorSecurityOwner() (securityOwner, error) {
	return securityOwner{id: strconv.Itoa(os.Getuid()), auditKey: "os_uid"}, nil
}

func lockOperatorSecurity(directory string) (func(), error) {
	return Lock(filepath.Join(directory, "authority.lock"))
}

func finishOperatorSecurityResponse(context.Context) {}

func readOperatorSecurityResponse(connection net.Conn) ([]byte, error) {
	return io.ReadAll(io.LimitReader(connection, securityIPCBytes+1))
}

func listenOperatorSecurity(directory string) (net.Listener, error) {
	path := filepath.Join(directory, "authority.sock")
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("remote security IPC path is not a socket; preserve it and inspect")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		return nil, err
	}

	return listener, nil
}

func dialOperatorSecurity(ctx context.Context, directory string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 3 * time.Second}
	return dialer.DialContext(ctx, "unix", filepath.Join(directory, "authority.sock"))
}

func operatorSecurityPeerPID(connection net.Conn, serverSide bool) (int, func(), error) {
	socket, ok := connection.(*net.UnixConn)
	if !ok {
		return 0, nil, errors.New("remote security transport is not a Unix socket")
	}

	uid, pid, err := securityPeer(socket)
	if err != nil || uid != os.Getuid() || (serverSide && pid <= 0) {
		return 0, nil, errors.New("remote security peer has an invalid Unix identity")
	}

	return pid, nil, nil
}
