package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/remote"
)

type devicePairingView struct {
	Origin string `json:"origin"`
	Status string `json:"status"`
	Code   string `json:"code"`
}

func pairingResult(view *devicePairingView, err error) *C.char {
	reply := struct {
		Pairing *devicePairingView `json:"devicePairing,omitempty"`
		Message string             `json:"message,omitempty"`
	}{Pairing: view}
	if err != nil {
		reply.Message = err.Error()
	}

	data, _ := json.Marshal(reply)
	return C.CString(string(data))
}

//export DockpipeMobileNewDevice
func DockpipeMobileNewDevice(origin, node, key *C.char, saved **C.char, size *C.int) *C.char {
	*saved = nil
	*size = 0
	pending, err := network.NewDeviceEnrollment(C.GoString(origin), C.GoString(node), C.GoString(key))
	if err != nil {
		return pairingResult(nil, err)
	}
	defer wipeDeviceKeys(pending)

	data, err := json.Marshal(pending)
	if err != nil {
		return pairingResult(nil, err)
	}
	defer clear(data)

	return pairingResult(nil, copyEnrollmentToBridge(data, saved, size))
}

func wipeDeviceKeys(device *network.DeviceEnrollment) {
	clear(device.Client.PrivateKey)
	clear(device.Device.PrivateKey)
}

func decodePendingDevice(origin *C.char, data *C.char, size C.int) (*network.DeviceEnrollment, error) {
	invalid := errors.New("the pending phone enrollment is invalid")
	if size <= 0 || size > network.MaxInvitationBytes {
		return nil, invalid
	}

	encoded := C.GoBytes(unsafe.Pointer(data), size)
	defer clear(encoded)

	device := new(network.DeviceEnrollment)
	if remote.Decode(encoded, device) != nil || device.Origin != C.GoString(origin) {
		wipeDeviceKeys(device)
		return nil, invalid
	}

	return device, nil
}

//export DockpipeMobileRequestDevicePairing
func DockpipeMobileRequestDevicePairing(origin, data *C.char, size C.int) *C.char {
	device, err := decodePendingDevice(origin, data, size)
	if err != nil {
		return pairingResult(nil, err)
	}
	defer wipeDeviceKeys(device)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	status, err := device.Request(ctx)
	if err != nil {
		return pairingResult(nil, err)
	}

	return pairingResult(&devicePairingView{
		Origin: device.Origin, Status: status.Status, Code: status.Code,
	}, nil)
}

//export DockpipeMobileActivateDevice
func DockpipeMobileActivateDevice(origin, data *C.char, size C.int, saved **C.char, savedSize *C.int, recovery **C.char, recoverySize *C.int) *C.char {
	connection.Lock()
	defer connection.Unlock()

	*saved = nil
	*savedSize = 0
	*recovery = nil
	*recoverySize = 0
	if connection.session != nil {
		return result(nil, errors.New("lock the current network before connecting another"))
	}

	device, err := decodePendingDevice(origin, data, size)
	if err != nil {
		return result(nil, err)
	}
	defer wipeDeviceKeys(device)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session, environments, enrollment, capsule, err := device.ActivateWithRecovery(ctx)
	defer clear(enrollment)
	defer clear(capsule)
	if err != nil {
		copyPairingRecoveryToBridge(capsule, recovery, recoverySize)
		return result(nil, err)
	}

	if err := copyEnrollmentToBridge(enrollment, saved, savedSize); err != nil {
		return result(nil, revokeUnsavedEnrollment(ctx, session, err))
	}

	setMobileSession(session)
	view := connectionState(environments)
	view.PairingGeneration = strconv.FormatUint(connection.generation, 10)
	return encodeState(view, nil)
}
