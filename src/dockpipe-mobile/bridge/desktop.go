package main

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/remote"
)

var mobileDesktop struct {
	sync.Mutex
	sequence uint64
	session  *network.Session
	handle   *network.MobileDesktop
}

type desktopBridgeRequest struct {
	Action  string                       `json:"action"`
	Target  network.MobileDesktopTarget  `json:"target"`
	Handle  uint64                       `json:"handle"`
	Control bool                         `json:"control"`
	Events  []network.MobileDesktopInput `json:"events"`
}

type desktopBridgeResult struct {
	Handle  uint64                        `json:"handle,omitempty"`
	Targets []network.MobileDesktopTarget `json:"targets,omitempty"`
	State   string                        `json:"state,omitempty"`
	Message string                        `json:"message,omitempty"`
	Control bool                          `json:"control,omitempty"`
}

//export DockpipeMobileDesktopRequest
func DockpipeMobileDesktopRequest(data *C.char, size C.int) *C.char {
	var request desktopBridgeRequest
	var result desktopBridgeResult
	if data == nil || size <= 0 || size > 4096 || remote.Decode(C.GoBytes(unsafe.Pointer(data), size), &request) != nil {
		result.Message = "invalid desktop request"
	} else {
		result = desktopOperation(request)
	}

	wire, _ := json.Marshal(result)
	return C.CString(string(wire))
}

func desktopOperation(request desktopBridgeRequest) desktopBridgeResult {
	if request.Action == "list" {
		return desktopTargets()
	}
	if request.Action == "open" {
		return startDesktop(request.Target, request.Control)
	}

	mobileDesktop.Lock()
	defer mobileDesktop.Unlock()
	if mobileDesktop.handle == nil || request.Handle != mobileDesktop.sequence {
		return desktopBridgeResult{State: "closed"}
	}

	var err error
	switch request.Action {
	case "close":
		mobileDesktop.handle.Close()
	case "input":
		err = mobileDesktop.handle.SendInput(request.Events)
	case "release_input":
		err = mobileDesktop.handle.ReleaseInput()
	case "status":
	default:
		return desktopBridgeResult{Message: "unsupported desktop operation"}
	}
	status := mobileDesktop.handle.Status()
	if status.State == "closed" {
		mobileDesktop.handle, mobileDesktop.session = nil, nil
	}
	message := status.Message
	if err != nil && message == "" {
		message = err.Error()
	}
	return desktopBridgeResult{Handle: request.Handle, State: status.State, Message: message, Control: status.Control}
}

func desktopTargets() desktopBridgeResult {
	connection.Lock()
	session := connection.session
	connection.Unlock()
	if session == nil {
		return desktopBridgeResult{Message: "sign in to view remote desktops"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	targets, err := session.MobileDesktopTargets(ctx)

	connection.Lock()
	current := connection.session == session
	connection.Unlock()
	if !current {
		return desktopBridgeResult{Message: "the network session changed. Reload the desktop list"}
	}
	if err != nil {
		return desktopBridgeResult{Message: err.Error()}
	}
	return desktopBridgeResult{Targets: targets}
}

func startDesktop(target network.MobileDesktopTarget, control bool) desktopBridgeResult {
	if !connection.TryLock() {
		return desktopBridgeResult{Message: "the network is updating. Try again when it is ready"}
	}
	defer connection.Unlock()
	if connection.session == nil {
		return desktopBridgeResult{Message: "sign in to view a remote desktop"}
	}

	mobileDesktop.Lock()
	defer mobileDesktop.Unlock()
	if mobileDesktop.handle != nil {
		if mobileDesktop.handle.Status().State != "closed" {
			return desktopBridgeResult{Message: "the current desktop is still closing"}
		}
		mobileDesktop.handle, mobileDesktop.session = nil, nil
	}
	if mobileDesktop.sequence == (1<<53)-1 {
		return desktopBridgeResult{Message: "desktop viewer handle range exhausted"}
	}

	var desktop *network.MobileDesktop
	var err error
	if control {
		desktop, err = connection.session.StartMobileDesktopControl(context.Background(), target)
	} else {
		desktop, err = connection.session.StartMobileDesktop(context.Background(), target)
	}
	if err != nil {
		return desktopBridgeResult{Message: err.Error()}
	}
	mobileDesktop.sequence++
	mobileDesktop.handle, mobileDesktop.session = desktop, connection.session
	return desktopBridgeResult{Handle: mobileDesktop.sequence, State: "opening"}
}

//export DockpipeMobileDesktopFrame
func DockpipeMobileDesktopFrame(handle, after C.uint64_t, sequence *C.uint64_t, width, height *C.int) unsafe.Pointer {
	if sequence == nil || width == nil || height == nil {
		return nil
	}
	mobileDesktop.Lock()
	defer mobileDesktop.Unlock()
	if mobileDesktop.handle == nil || uint64(handle) != mobileDesktop.sequence {
		return nil
	}

	frame := mobileDesktop.handle.FrameAfter(uint64(after))
	frameWidth, frameHeight := frame.Width, frame.Height
	if frame.Sequence == 0 || frameWidth <= 0 || frameWidth > math.MaxInt32 ||
		frameHeight <= 0 || frameHeight > math.MaxInt32 {
		return nil
	}
	*sequence, *width, *height = C.uint64_t(frame.Sequence), C.int(frameWidth), C.int(frameHeight)
	return C.CBytes(frame.Pixels)
}

func abandonMobileDesktop(session *network.Session) {
	mobileDesktop.Lock()
	defer mobileDesktop.Unlock()
	if mobileDesktop.session == session && mobileDesktop.handle != nil {
		mobileDesktop.handle.Close()
	}
}
