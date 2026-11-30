package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

type profileIntent struct {
	SessionGeneration uint64                 `json:"session_generation,string"`
	Action            string                 `json:"action"`
	Target            contract.FeatureTarget `json:"target"`
	OriginalTarget    contract.FeatureTarget `json:"originalTarget"`
	Profile           string                 `json:"profile"`
	ID                string                 `json:"id"`
	Machine           string                 `json:"machine"`
}

type appResult struct {
	Apps    []network.MobileApp `json:"apps"`
	Run     network.RunDetails  `json:"run"`
	Message string              `json:"message"`
}

//export DockpipeMobileApp
func DockpipeMobileApp(data *C.char, size C.int) *C.char {
	var request profileIntent
	var result appResult
	if data == nil || size <= 0 || size > 4096 || remote.Decode(C.GoBytes(unsafe.Pointer(data), size), &request) != nil {
		result.Message = "invalid app request"
	} else {
		result = appOperation(request)
	}
	wire, _ := json.Marshal(result)
	return C.CString(string(wire))
}

func appOperation(request profileIntent) appResult {
	connection.Lock()
	session := connection.session
	generation := connection.generation
	connection.Unlock()

	if session == nil {
		return appResult{Message: "sign in to use remote apps"}
	}
	if request.SessionGeneration == 0 || request.SessionGeneration != generation {
		return appResult{Message: "the network changed before the app request started"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var result appResult
	var err error
	switch request.Action {
	case "list":
		result.Apps, err = session.Apps(ctx)
	case "launch":
		result.Run, err = session.LaunchApp(ctx, request.Target, request.Profile)
	case "retry":
		result.Run, err = session.RetryAppLaunch(ctx, request.Target, request.Profile, request.ID)
	case "retry-current":
		result.Run, err = session.RetryAppLaunchOnCurrentGeneration(ctx, request.OriginalTarget, request.Target, request.Profile, request.ID)
	case "status":
		result.Run, err = session.RunStatus(ctx, request.ID, request.Machine)
	default:
		err = errors.New("unsupported app operation")
	}
	if err != nil {
		result.Message = err.Error()
	}

	return result
}
