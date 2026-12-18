package remote

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"dockpipe/src/lib/infrastructure"
)

func operatorSecurityOwner() (securityOwner, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return securityOwner{}, err
	}

	return securityOwner{id: user.User.Sid.String(), auditKey: "os_sid"}, nil
}

func lockOperatorSecurity(directory string) (func(), error) {
	return infrastructure.TryLockPrivateState(directory, "authority.lock")
}

type operatorSecurityPipeAddress struct {
	ID string `json:"id"`
}

func listenOperatorSecurity(directory string) (net.Listener, error) {
	owner, err := operatorSecurityOwner()
	if err != nil {
		return nil, err
	}

	id, err := Secret()
	if err != nil {
		return nil, err
	}
	listener, err := winio.ListenPipe(`\\.\pipe\dockpipe-operator-`+id, &winio.PipeConfig{
		SecurityDescriptor: "O:" + owner.id + "D:P(A;;GA;;;" + owner.id + ")",
		InputBufferSize:    securityIPCBytes,
		OutputBufferSize:   securityIPCBytes,
	})
	if err != nil {
		return nil, err
	}

	// Publish the random name only after acquiring the authority lock and
	// creating the private listener. Other users cannot reserve it in advance.
	address := operatorSecurityPipeAddress{ID: id}
	if err := WritePrivate(filepath.Join(directory, "authority-pipe.json"), address); err != nil {
		_ = listener.Close()
		return nil, err
	}

	return listener, nil
}

func dialOperatorSecurity(ctx context.Context, directory string) (net.Conn, error) {
	var address operatorSecurityPipeAddress
	if err := readPrivateBounded(filepath.Join(directory, "authority-pipe.json"), &address, 128); err != nil {
		return nil, err
	}
	id, err := hex.DecodeString(address.ID)
	if err != nil || len(id) != 32 {
		return nil, errors.New("invalid remote security pipe address")
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return winio.DialPipeContext(ctx, `\\.\pipe\dockpipe-operator-`+address.ID)
}

func operatorSecurityPeerPID(connection net.Conn, serverSide bool) (int, func(), error) {
	pipe, ok := connection.(interface{ Fd() uintptr })
	if !ok {
		return 0, nil, errors.New("remote security transport is not a Windows named pipe")
	}

	// The connection remains owned by this caller until peer verification ends.
	handle := windows.Handle(pipe.Fd())
	var pid uint32
	var err error
	if serverSide {
		err = windows.GetNamedPipeClientProcessId(handle, &pid)
	} else {
		err = windows.GetNamedPipeServerProcessId(handle, &pid)
	}
	if err != nil || pid == 0 {
		return 0, nil, errors.New("cannot verify remote security pipe peer")
	}

	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, nil, err
	}
	release := func() { _ = windows.CloseHandle(process) }
	if err := verifyOperatorSecurityProcess(process, pid, serverSide); err != nil {
		release()
		return 0, nil, err
	}

	// Retain the process identity throughout the exchange so Windows cannot
	// recycle the verified PID while the authority is using it.
	return int(pid), release, nil
}

func verifyOperatorSecurityProcess(process windows.Handle, pid uint32, serverSide bool) error {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()

	peer, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if !peer.User.Sid.Equals(current.User.Sid) {
		return errors.New("remote security pipe peer belongs to a different Windows account")
	}

	var currentSession, peerSession uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &currentSession); err != nil {
		return err
	}
	if err := windows.ProcessIdToSessionId(pid, &peerSession); err != nil {
		return err
	}
	if currentSession == peerSession && (currentSession != 0 || pid == windows.GetCurrentProcessId()) {
		return nil
	}
	return verifyServiceConsolePair(process, pid, serverSide, currentSession, peerSession)
}

func readOperatorSecurityResponse(connection net.Conn) ([]byte, error) {
	return bufio.NewReaderSize(connection, securityIPCBytes+1).ReadSlice('\n')
}

func finishOperatorSecurityResponse(ctx context.Context) {
	// Closing a Windows pipe can discard unread data. The client reads one
	// complete response frame and closes the connection to end the exchange.
	<-ctx.Done()
}
