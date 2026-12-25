//go:build windows

package remote

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"dockpipe/src/lib/infrastructure/osauth"
)

const BrokerServiceName = "DockpipeBroker"
const promptPrefix = "dockpipe-console/v1 "
const promptPipe = `\\.\pipe\dockpipe-console-`

func registeredBrokerPID() (uint32, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(manager)
	name, err := windows.UTF16PtrFromString(BrokerServiceName)
	if err != nil {
		return 0, err
	}
	handle, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}
	service := mgr.Service{Name: BrokerServiceName, Handle: handle}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return 0, err
	}
	if status.State != svc.Running {
		return 0, errors.New("the Windows broker service is not running")
	}
	return status.ProcessId, nil
}

// The caller has checked the kernel pipe peer's account SID and retains its
// process handle for the whole exchange. Never allow arbitrary session-zero
// processes or a second installation to become a prompt or signing authority.
func verifyServiceConsolePair(peer windows.Handle, pid uint32, serverSide bool, localSession, remoteSession uint32) error {
	brokerPID := windows.GetCurrentProcessId()
	serviceSession, consoleSession := localSession, remoteSession
	if !serverSide {
		brokerPID = pid
		serviceSession, consoleSession = remoteSession, localSession
	}
	registered, err := registeredBrokerPID()
	if err != nil || !validConsolePair(serviceSession, consoleSession, windows.WTSGetActiveConsoleSessionId(), registered, brokerPID) {
		return errors.New("the pipe must connect the registered broker to the active Windows console")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(peer, 0, &buffer[0], &size); err != nil {
		return err
	}
	path := windows.UTF16ToString(buffer[:size])
	if !strings.EqualFold(path, self) {
		return errors.New("the service and console helper must use the same installed Dockpipe executable")
	}
	local, err := os.Stat(self)
	if err != nil {
		return err
	}
	other, err := os.Stat(path)
	if err != nil || !os.SameFile(local, other) {
		return errors.New("the service and console helper must use the same installed Dockpipe executable")
	}
	return nil
}

func sessionOf(pid int) (uint32, error) {
	var session uint32
	err := windows.ProcessIdToSessionId(uint32(pid), &session)
	return session, err
}

func bindConsolePrompt(ctx context.Context, connection net.Conn, requester int) context.Context {
	return osauth.WithConsolePrompt(ctx, func(promptCtx context.Context) error {
		return promptOnConsole(promptCtx, connection, requester)
	})
}

func promptOnConsole(ctx context.Context, connection net.Conn, requester int) error {
	owner, err := operatorSecurityOwner()
	if err != nil {
		return err
	}
	id, err := Secret()
	if err != nil {
		return err
	}
	listener, err := winio.ListenPipe(promptPipe+id, &winio.PipeConfig{
		SecurityDescriptor: "O:" + owner.id + "D:P(A;;GA;;;" + owner.id + ")",
		InputBufferSize:    128,
		OutputBufferSize:   128,
	})
	if err != nil {
		return err
	}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	if _, err := fmt.Fprintln(connection, promptPrefix+id); err != nil {
		return err
	}
	helper, err := listener.Accept()
	if err != nil {
		return err
	}
	defer helper.Close()
	pid, release, err := operatorSecurityPeerPID(helper, true)
	if err != nil {
		return err
	}
	defer release()
	if pid == requester {
		return errors.New("the requesting process cannot confirm its own unlock")
	}
	return verifyConsoleHelper(ctx, helper)
}

func validPromptID(id string) bool {
	if len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// The CLI only starts the helper. It cannot assert success on the original
// request pipe. The broker independently authenticates the helper process.
func readSecurityReply(ctx context.Context, connection net.Conn, serverPID int, action string) ([]byte, error) {
	frame, err := readOperatorSecurityResponse(connection)
	if err != nil || !bytes.HasPrefix(frame, []byte(promptPrefix)) {
		return frame, err
	}
	id := strings.TrimSuffix(string(frame[len(promptPrefix):]), "\n")
	session, err := sessionOf(serverPID)
	if err != nil || session != 0 || !validPromptID(id) || (action != "unlock" && action != "policy" && action != "forward" && action != "host-approval" && action != "local-approve") {
		return nil, errors.New("unexpected Windows console authentication request")
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "remote", "broker-hello", id)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("the Windows Hello verification failed or was cancelled")
	}
	return readOperatorSecurityResponse(connection)
}

// RunConsoleHelper is a single-use Windows Hello prompt in the console
// session. Only the running SCM broker can initiate its private exchange.
func RunConsoleHelper(ctx context.Context, id string) error {
	if !validPromptID(id) {
		return errors.New("invalid Windows Hello rendezvous")
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	dial, cancelDial := context.WithTimeout(ctx, 3*time.Second)
	defer cancelDial()
	pipe, err := winio.DialPipeContext(dial, promptPipe+id)
	if err != nil {
		return err
	}
	defer pipe.Close()
	pid, release, err := operatorSecurityPeerPID(pipe, false)
	if err != nil {
		return err
	}
	defer release()
	session, err := sessionOf(pid)
	if err != nil || session != 0 {
		return errors.New("the registered broker service is required for Windows Hello")
	}
	platform, err := osauth.New()
	if err != nil {
		return err
	}
	return confirmConsolePrompt(ctx, pipe, func(ctx context.Context) error {
		return platform.Authenticate(ctx, os.Getpid())
	})
}
