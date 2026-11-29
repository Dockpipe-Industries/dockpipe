//go:build windows && (amd64 || arm64)

package osauth

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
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
)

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
