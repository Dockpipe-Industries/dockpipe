package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

var mobileTerminal struct {
	sync.Mutex
	session *network.Session
	handle  *network.MobileTerminal
	owner   string
}

// Published with connection.session so Qt can snapshot it without blocking on network I/O.
var terminalDispatchGeneration atomic.Uint64

type terminalIntent struct {
	SessionGeneration uint64                 `json:"session_generation,string"`
	Action            string                 `json:"action"`
	Owner             string                 `json:"owner"`
	Target            contract.FeatureTarget `json:"target"`
	Root              string                 `json:"root"`
	Epoch             string                 `json:"epoch"`
	Container         string                 `json:"container,omitempty"`
	Restricted        bool                   `json:"restricted,omitempty"`
	Shell             string                 `json:"shell,omitempty"`
	Input             string                 `json:"input"`
	Columns           int                    `json:"columns"`
	Rows              int                    `json:"rows"`
}

type terminalResult struct {
	Active           bool   `json:"active"`
	Waiting          bool   `json:"waiting"`
	Draining         bool   `json:"draining"`
	MoreOutput       bool   `json:"moreOutput"`
	IncompleteOutput bool   `json:"incompleteOutput"`
	InputNotSent     bool   `json:"inputNotSent"`
	CleanupOnly      bool   `json:"cleanupOnly"`
	State            string `json:"state"`
	Data             []byte `json:"data"`
	Message          string `json:"message"`
	Reason           string `json:"reason"`
	Truncated        bool   `json:"truncated"`
}

//export DockpipeMobileTerminalSession
func DockpipeMobileTerminalSession() C.ulonglong {
	return C.ulonglong(terminalDispatchGeneration.Load())
}

//export DockpipeMobileTerminal
func DockpipeMobileTerminal(data *C.char, size C.int) *C.char {
	var request terminalIntent
	var result terminalResult
	if data == nil || size <= 0 || size > 8192 || remote.Decode(C.GoBytes(unsafe.Pointer(data), size), &request) != nil {
		result.Message = "invalid terminal request"
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 11*time.Second)
		defer cancel()
		result = terminalOperation(ctx, request)
	}
	wire, _ := json.Marshal(result)
	return C.CString(string(wire))
}

func terminalOperation(ctx context.Context, request terminalIntent) terminalResult {
	if !contract.ValidID(request.Owner) {
		return terminalResult{Message: "invalid terminal owner", InputNotSent: request.Action == "input"}
	}

	mobileTerminal.Lock()
	defer mobileTerminal.Unlock()

	connection.Lock()
	session := connection.session
	openSessionMatches := session != nil && request.SessionGeneration != 0 && request.SessionGeneration == connection.generation
	connection.Unlock()

	if request.Action == "open" && !openSessionMatches {
		return terminalResult{Message: "the network session changed before terminal open"}
	}
	if request.Action != "open" &&
		(mobileTerminal.handle == nil || mobileTerminal.session != session || mobileTerminal.owner != request.Owner) {
		return terminalResult{State: "closed", InputNotSent: request.Action == "input"}
	}

	var view contract.TerminalView
	var err error
	var incompleteOutput bool
	switch {
	case request.Action == "close":
		closingHandle := mobileTerminal.handle
		view, err = closeMobileTerminal(ctx)
		if err == nil && closingHandle != nil {
			incompleteOutput = closingHandle.IncompleteOutput()
		}
	case request.Action == "open":
		if mobileTerminal.handle != nil {
			err = errors.New("close the current terminal before opening another")
		} else {
			var handle *network.MobileTerminal
			if request.Container != "" && request.Root == "" && !request.Restricted {
				handle, view, err = session.OpenMobileContainerTerminal(ctx, request.Target, request.Epoch, request.Container,
					request.Shell, request.Columns, request.Rows)
			} else if request.Restricted && request.Container == "" && request.Shell == "" {
				handle, view, err = session.OpenMobileRestrictedTerminal(ctx, request.Target, request.Epoch, request.Root, request.Columns, request.Rows)
			} else if request.Container == "" && request.Shell == "" {
				handle, view, err = session.OpenMobileTerminal(ctx, request.Target, request.Epoch, request.Root, request.Columns, request.Rows)
			} else {
				err = errors.New("select a workspace or an exact container for the terminal")
			}
			if handle != nil {
				mobileTerminal.handle, mobileTerminal.session, mobileTerminal.owner = handle, session, request.Owner
			}
		}
	default:
		switch request.Action {
		case "poll":
			view, err = mobileTerminal.handle.Poll(ctx)
		case "input":
			view, err = mobileTerminal.handle.Input(ctx, []byte(request.Input))
		case "retry-input":
			view, err = mobileTerminal.handle.RetryInput(ctx)
		case "resize":
			view, err = mobileTerminal.handle.Resize(ctx, request.Columns, request.Rows)
		default:
			err = errors.New("unsupported terminal operation")
		}
	}

	result := terminalResult{
		Active: mobileTerminal.handle != nil, State: view.State,
		Data: view.Data, Truncated: view.Truncated, Reason: view.Reason, IncompleteOutput: incompleteOutput,
	}
	if mobileTerminal.handle != nil {
		result.Waiting = mobileTerminal.handle.AwaitingInput()
		result.Draining = mobileTerminal.handle.Draining()
		result.MoreOutput = mobileTerminal.handle.MoreOutput()
		if !result.Draining {
			result.IncompleteOutput = mobileTerminal.handle.IncompleteOutput()
		}
		result.CleanupOnly = mobileTerminal.handle.CleanupOnly()
	}
	if err != nil {
		result.Message = err.Error()
		result.InputNotSent = request.Action == "input" && network.IsTerminalInputNotSent(err)
		if request.Action == "open" && !(mobileTerminal.owner == request.Owner && result.CleanupOnly) {
			result.Active = false
			result.Waiting = false
		}
	}

	return result
}

func closeMobileTerminal(ctx context.Context) (contract.TerminalView, error) {
	if mobileTerminal.handle == nil {
		return contract.TerminalView{State: "closed"}, nil
	}
	view, err := mobileTerminal.handle.Close(ctx)
	if err == nil {
		mobileTerminal.handle, mobileTerminal.session, mobileTerminal.owner = nil, nil, ""
	}
	return view, err
}

func abandonMobileTerminal(session *network.Session) {
	mobileTerminal.Lock()
	defer mobileTerminal.Unlock()
	if session != nil && mobileTerminal.session == session {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = closeMobileTerminal(ctx)
		// Sign-out also revokes the broker's admission even if the final close
		// acknowledgement was lost. No heartbeats survive this transition.
		mobileTerminal.handle, mobileTerminal.session, mobileTerminal.owner = nil, nil, ""
	}
}
