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
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/browserrender"
	"dockpipe/src/lib/infrastructure/remote"
)

var mobileBrowser struct {
	sync.Mutex
	sequence uint64
	current  *browserOperation
	route    *browserRoute
	rendered *renderedBrowser
}

type browserOperation struct {
	id      uint64
	context context.Context
	cancel  context.CancelFunc
	started bool
}

type browserRoute struct {
	id      uint64
	session *network.Session
	proxy   *network.BrowserProxy
}

type browserRouteDetails struct {
	Port     int    `json:"port"`
	Password string `json:"password"`
}

type browserIntent struct {
	Action  string                 `json:"action"`
	Target  contract.FeatureTarget `json:"target"`
	URL     string                 `json:"url"`
	Command browserrender.Command  `json:"command"`
	Width   int                    `json:"width"`
	Height  int                    `json:"height"`
}

type browserMachine struct {
	contract.FeatureTarget
	Interactive bool `json:"interactive"`
}

type browserResult struct {
	Machines []browserMachine           `json:"machines,omitempty"`
	Page     *network.MobileBrowserPage `json:"page,omitempty"`
	Route    *browserRouteDetails       `json:"route,omitempty"`
	Message  string                     `json:"message,omitempty"`
	Render   *browserrender.View        `json:"render,omitempty"`
}

//export DockpipeMobileBeginBrowser
func DockpipeMobileBeginBrowser() C.ulonglong {
	mobileBrowser.Lock()
	defer mobileBrowser.Unlock()
	if mobileBrowser.current != nil {
		mobileBrowser.current.cancel()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	mobileBrowser.sequence++
	mobileBrowser.current = &browserOperation{id: mobileBrowser.sequence, context: ctx, cancel: cancel}
	return C.ulonglong(mobileBrowser.sequence)
}

//export DockpipeMobileCancelBrowser
func DockpipeMobileCancelBrowser(id C.ulonglong) {
	mobileBrowser.Lock()
	defer mobileBrowser.Unlock()
	finishBrowserRequest(uint64(id))
	closeBrowserRoute(uint64(id))
	if mobileBrowser.rendered != nil && mobileBrowser.rendered.operation == uint64(id) {
		closeRenderedBrowser()
	}
}

//export DockpipeMobileBrowserRouteActive
func DockpipeMobileBrowserRouteActive(id C.ulonglong) C.int {
	mobileBrowser.Lock()
	defer mobileBrowser.Unlock()
	route := mobileBrowser.route
	if route != nil && route.id == uint64(id) && route.proxy.Active() {
		return 1
	}
	return 0
}

func finishBrowserRequest(id uint64) {
	if operation := mobileBrowser.current; operation != nil && operation.id == id {
		operation.cancel()
		mobileBrowser.current = nil
	}
}

func closeBrowserRoute(id uint64) {
	if route := mobileBrowser.route; route != nil && route.id == id {
		route.proxy.Close()
		mobileBrowser.route = nil
	}
}

func abandonMobileBrowser(session *network.Session) {
	mobileBrowser.Lock()
	defer mobileBrowser.Unlock()
	if route := mobileBrowser.route; route != nil && route.session == session {
		closeBrowserRoute(route.id)
	}
	if mobileBrowser.rendered != nil && mobileBrowser.rendered.session == session {
		closeRenderedBrowser()
	}
}

//export DockpipeMobileBrowser
func DockpipeMobileBrowser(id C.ulonglong, data *C.char, size C.int) *C.char {
	mobileBrowser.Lock()
	operation := mobileBrowser.current
	if operation == nil || operation.id != uint64(id) || operation.started {
		mobileBrowser.Unlock()
		return C.CString(`{"message":"browser request was cancelled"}`)
	}
	operation.started = true
	mobileBrowser.Unlock()
	defer func() {
		mobileBrowser.Lock()
		defer mobileBrowser.Unlock()
		finishBrowserRequest(operation.id)
	}()

	var request browserIntent
	var result browserResult
	if data == nil || size <= 0 || size > 8192 || remote.Decode(C.GoBytes(unsafe.Pointer(data), size), &request) != nil {
		result.Message = "invalid browser request"
	} else {
		var err error
		result, err = runBrowserOperation(operation, request)
		if err != nil {
			result.Message = err.Error()
		}
	}
	serialized, _ := json.Marshal(result)
	return C.CString(string(serialized))
}

func runBrowserOperation(operation *browserOperation, request browserIntent) (browserResult, error) {
	ctx := operation.context
	connection.Lock()
	session := connection.session
	connection.Unlock()
	if session == nil {
		return browserResult{}, errors.New("sign in to use the remote browser")
	}
	if err := ctx.Err(); err != nil {
		return browserResult{}, err
	}

	switch request.Action {
	case "list":
		catalog, err := session.MobileBrowserCatalog(ctx)
		if err != nil {
			return browserResult{}, err
		}
		machines := make([]browserMachine, 0, len(catalog))
		for _, machine := range catalog {
			machines = append(machines, browserMachine{FeatureTarget: machine.Target, Interactive: machine.BrowserRenderer != ""})
		}
		return browserResult{Machines: machines}, nil
	case "open":
		page, err := session.LoadMobileBrowserPage(ctx, request.Target, request.URL)
		if err != nil {
			return browserResult{}, err
		}
		return browserResult{Page: &page}, nil
	case "interactive":
		return startInteractiveBrowser(operation, session, request)
	case "renderer-open":
		return startRenderedBrowser(operation, session, request)
	case "renderer-command":
		return runRenderedBrowser(operation.context, session, request.Command)
	default:
		return browserResult{}, errors.New("unsupported browser operation")
	}
}

func startInteractiveBrowser(operation *browserOperation, session *network.Session, request browserIntent) (browserResult, error) {
	proxy, err := session.StartBrowserProxy(operation.context, request.Target, request.URL)
	if err != nil {
		return browserResult{}, err
	}

	connection.Lock()
	defer connection.Unlock()
	mobileBrowser.Lock()
	defer mobileBrowser.Unlock()
	if connection.session != session || mobileBrowser.current != operation || operation.context.Err() != nil || !proxy.Active() {
		proxy.Close()
		return browserResult{}, errors.New("browser session changed while connecting")
	}
	if previous := mobileBrowser.route; previous != nil {
		closeBrowserRoute(previous.id)
	}
	mobileBrowser.route = &browserRoute{id: operation.id, session: session, proxy: proxy}
	return browserResult{Route: &browserRouteDetails{Port: proxy.Port, Password: proxy.Password}}, nil
}
