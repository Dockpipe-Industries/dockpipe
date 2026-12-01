//go:build windows && (amd64 || arm64)

package osauth

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowsSessionChangeMessage = 0x02b1
	wtsConsoleDisconnect        = 0x02
	wtsRemoteDisconnect         = 0x04
	wtsSessionLogoff            = 0x06
	wtsSessionLockEvent         = 0x07
	wtsSessionUnlockEvent       = 0x08
)

var (
	helloUser32           = windows.NewLazySystemDLL("user32.dll")
	helloCreateWindow     = helloUser32.NewProc("CreateWindowExW")
	helloDestroyWindow    = helloUser32.NewProc("DestroyWindow")
	helloIsWindow         = helloUser32.NewProc("IsWindow")
	helloShowWindow       = helloUser32.NewProc("ShowWindow")
	helloForegroundWindow = helloUser32.NewProc("SetForegroundWindow")
	helloPeekMessage      = helloUser32.NewProc("PeekMessageW")
	helloDispatchMessage  = helloUser32.NewProc("DispatchMessageW")
	helloComctl32         = windows.NewLazySystemDLL("comctl32.dll")
	helloSetSubclass      = helloComctl32.NewProc("SetWindowSubclass")
	helloRemoveSubclass   = helloComctl32.NewProc("RemoveWindowSubclass")
	helloDefaultSubclass  = helloComctl32.NewProc("DefSubclassProc")
	helloWTS              = windows.NewLazySystemDLL("wtsapi32.dll")
	helloRegisterSession  = helloWTS.NewProc("WTSRegisterSessionNotification")
	helloRemoveSession    = helloWTS.NewProc("WTSUnRegisterSessionNotification")
	helloSessionWindows   sync.Map
	helloSessionProcedure = windows.NewCallback(windowsHelloSessionProcedure)
)

type windowsHelloSession struct {
	id      uintptr
	changed atomic.Bool
}

func (session *windowsHelloSession) observe(event, id uintptr) {
	if id != session.id {
		return
	}
	switch event {
	case wtsConsoleDisconnect, wtsRemoteDisconnect, wtsSessionLogoff, wtsSessionLockEvent, wtsSessionUnlockEvent:
		session.changed.Store(true)
	}
}

func windowsHelloSessionProcedure(window, message, wParam, lParam, _, _ uintptr) uintptr {
	if message == windowsSessionChangeMessage {
		if value, found := helloSessionWindows.Load(window); found {
			value.(*windowsHelloSession).observe(wParam, lParam)
		}
	}
	result, _, _ := helloDefaultSubclass.Call(window, message, wParam, lParam)
	return result
}

// Register on the same STA thread that owns and pumps the Hello window.
func watchWindowsHelloSession(window uintptr) (*windowsHelloSession, func(), error) {
	const notifyForThisSession = 0
	const subclassID = 1
	for _, procedure := range []*windows.LazyProc{
		helloSetSubclass, helloRemoveSubclass, helloDefaultSubclass, helloRegisterSession, helloRemoveSession,
	} {
		if err := procedure.Find(); err != nil {
			return nil, nil, errors.New("Windows session change notifications are unavailable")
		}
	}

	var sessionID uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &sessionID); err != nil {
		return nil, nil, fmt.Errorf("identify the Windows Hello session: %w", err)
	}
	session := &windowsHelloSession{id: uintptr(sessionID)}
	helloSessionWindows.Store(window, session)
	removeSubclass := func() {
		helloRemoveSubclass.Call(window, helloSessionProcedure, subclassID)
		helloSessionWindows.Delete(window)
	}
	if installed, _, err := helloSetSubclass.Call(window, helloSessionProcedure, subclassID, 0); installed == 0 {
		helloSessionWindows.Delete(window)
		return nil, nil, fmt.Errorf("monitor Windows Hello session changes: %w", err)
	}
	if registered, _, err := helloRegisterSession.Call(window, notifyForThisSession); registered == 0 {
		removeSubclass()
		return nil, nil, fmt.Errorf("register Windows Hello session change notifications: %w", err)
	}
	return session, func() {
		helloRemoveSession.Call(window)
		removeSubclass()
	}, nil
}

type windowsMessage struct {
	window  uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x       int32
	y       int32
	private uint32
}

func newWindowsHelloWindow() (uintptr, error) {
	const (
		windowWithCaptionAndSystemMenu = 0x00c80000
		centerStaticText               = 0x00000001
		useDefaultPosition             = 0x80000000
		showNormal                     = 1
	)

	// A broker-owned, ordinary top-level window anchors the OS dialog even
	// when unlock was requested by a terminal or a process without a window.
	windowClass, _ := windows.UTF16PtrFromString("STATIC")
	title, _ := windows.UTF16PtrFromString("Dockpipe Remote Access")
	window, _, err := helloCreateWindow.Call(0, uintptr(unsafe.Pointer(windowClass)),
		uintptr(unsafe.Pointer(title)), windowWithCaptionAndSystemMenu|centerStaticText,
		useDefaultPosition, useDefaultPosition, 420, 120, 0, 0, 0, 0)
	if window == 0 {
		return 0, fmt.Errorf("open the Windows Hello owner window: %w", err)
	}

	helloShowWindow.Call(window, showNormal)
	helloForegroundWindow.Call(window)

	return window, nil
}

func pumpWindowsHelloWindow(window uintptr) bool {
	const (
		removeMessage = 1
		quitMessage   = 0x0012
	)

	// A queue of ordinary window updates must not delay a pending lock event
	// past verification completion. Process session notifications first.
	for index := 0; index < 32; index++ {
		var message windowsMessage
		present, _, _ := helloPeekMessage.Call(uintptr(unsafe.Pointer(&message)), window,
			windowsSessionChangeMessage, windowsSessionChangeMessage, removeMessage)
		if present == 0 {
			break
		}
		if message.message == quitMessage {
			return false
		}
		helloDispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
		if index == 31 {
			return false
		}
	}

	for index := 0; index < 32; index++ {
		var message windowsMessage
		present, _, _ := helloPeekMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, removeMessage)
		if present == 0 {
			break
		}
		if message.message == quitMessage {
			return false
		}

		helloDispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
	}

	exists, _, _ := helloIsWindow.Call(window)
	return exists != 0
}
