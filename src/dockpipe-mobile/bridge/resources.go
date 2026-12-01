package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/workspacefiles"
)

type resourceRequest struct {
	network.MobileViewRequest
	Catalog           bool   `json:"catalog"`
	SessionGeneration uint64 `json:"session_generation,string"`
}

type resourceResult struct {
	network.MobileView
	Targets []network.MobileViewTarget `json:"targets"`
	Message string                     `json:"message"`
}

//export DockpipeMobileResource
func DockpipeMobileResource(data *C.char, size C.int) *C.char {
	var request resourceRequest
	result := resourceResult{}

	const maxViewIntent = 6*workspacefiles.MaxPathBytes + 8192
	const maxSaveIntent = maxViewIntent + 6*workspacefiles.MaxFileBytes
	if data == nil || size <= 0 || size > maxSaveIntent ||
		remote.Decode(C.GoBytes(unsafe.Pointer(data), size), &request) != nil ||
		(size > maxViewIntent && (request.View != "file-save" || request.Catalog)) {
		result.Message = "invalid remote view request"
	} else {
		result = resourceOperation(request)
	}

	wire, _ := json.Marshal(result)
	return C.CString(string(wire))
}

func resourceOperation(request resourceRequest) resourceResult {
	session, current := queuedMobileSession(request.SessionGeneration)
	if session == nil {
		return resourceResult{Message: "sign in to view remote resources"}
	}
	if !current {
		return resourceResult{Message: "the network changed before the resource request started"}
	}

	timeout := 18 * time.Second
	if request.View == "git-github-complete" && !request.Catalog {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var result resourceResult
	var err error
	if request.Catalog {
		result.Targets, result.Notice, err = session.ViewTargetsWithNotice(ctx, request.View)
	} else {
		result.MobileView, err = session.LoadView(ctx, request.MobileViewRequest)
	}
	if err != nil {
		result.Message = err.Error()
	}

	return result
}
