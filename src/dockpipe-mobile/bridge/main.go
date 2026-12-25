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
	"sync"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
)

var connection struct {
	sync.Mutex
	session    *network.Session
	generation uint64
}

func setMobileSession(session *network.Session) {
	if connection.session != session {
		connection.session = session
		connection.generation++
		if session == nil {
			terminalDispatchGeneration.Store(0)
		} else {
			terminalDispatchGeneration.Store(connection.generation)
		}
	}
}

type state struct {
	SignedIn                    bool                  `json:"signedIn"`
	NetworkOrigin               string                `json:"networkOrigin"`
	Message                     string                `json:"message"`
	Environments                []network.Environment `json:"environments"`
	HostApprovalPlatform        string                `json:"hostApprovalPlatform"`
	HostApprovalTest            bool                  `json:"hostApprovalTest"`
	ApprovalSession             string                `json:"approvalSession,omitempty"`
	PairingGeneration           string                `json:"pairingGeneration,omitempty"`
	SignOutGeneration           string                `json:"signOutGeneration,omitempty"`
	UnconfirmedRevocationOrigin string                `json:"unconfirmedRevocationOrigin,omitempty"`
	UnconfirmedRevocationHash   string                `json:"unconfirmedRevocationHash,omitempty"`
	UnconfirmedEnrollment       string                `json:"unconfirmedEnrollmentFingerprint,omitempty"`
}

func result(environments []network.Environment, err error) *C.char {
	return encodeState(connectionState(environments), err)
}

func connectionState(environments []network.Environment) state {
	view := state{SignedIn: connection.session != nil, Environments: environments}
	if view.SignedIn {
		view.NetworkOrigin = connection.session.Origin()
		view.HostApprovalTest = connection.session.CanTestHostApproval()
		view.HostApprovalPlatform = connection.session.HostApprovalPlatform()
		if view.HostApprovalTest {
			view.ApprovalSession = strconv.FormatUint(connection.generation, 10)
		}
	}
	return view
}

func encodeState(view state, err error) *C.char {
	if err != nil {
		view.Message = err.Error()
		var revocation *network.UnconfirmedRevocationError
		if errors.As(err, &revocation) {
			view.UnconfirmedRevocationOrigin = revocation.Origin
			view.UnconfirmedRevocationHash = revocation.SessionHash
			view.UnconfirmedEnrollment = revocation.EnrollmentFingerprint
		}
	}
	data, _ := json.Marshal(view) // The view contains only primitive values.
	return C.CString(string(data))
}

//export DockpipeMobileConnect
func DockpipeMobileConnect(link *C.char, size C.int) *C.char {
	return connect(link, size, nil, nil, nil, nil)
}

//export DockpipeMobilePair
func DockpipeMobilePair(link *C.char, size C.int, saved **C.char, savedSize *C.int, recovery **C.char, recoverySize *C.int) *C.char {
	*saved = nil
	*savedSize = 0
	*recovery = nil
	*recoverySize = 0

	return connect(link, size, saved, savedSize, recovery, recoverySize)
}

// Only the explicitly opted-in mobile qualification build sets this linker value.
var previewPairingMode = "disabled"

func connect(link *C.char, size C.int, saved **C.char, savedSize *C.int, recovery **C.char, recoverySize *C.int) *C.char {
	connection.Lock()
	defer connection.Unlock()

	if previewPairingMode != "enabled" {
		return result(nil, errors.New("test-network pairing requires a mobile preview build"))
	}

	if connection.session != nil {
		return result(nil, errors.New("lock or sign out of the current network before adding another"))
	}
	if link == nil || size <= 0 || size > network.MaxInvitationBytes {
		return result(nil, errors.New("use a valid Dockpipe pairing link"))
	}

	data := C.GoBytes(unsafe.Pointer(link), size)
	defer clear(data)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	session, environments, enrollment, capsule, err := network.PairWithRecovery(ctx, data)
	defer clear(enrollment)
	defer clear(capsule)
	if err != nil {
		if recovery != nil {
			copyPairingRecoveryToBridge(capsule, recovery, recoverySize)
		}

		return result(nil, err)
	}
	if saved != nil {
		if err := copyEnrollmentToBridge(enrollment, saved, savedSize); err != nil {
			return result(nil, revokeUnsavedEnrollment(ctx, session, err))
		}
	}

	setMobileSession(session)
	view := connectionState(environments)
	if saved != nil {
		view.PairingGeneration = strconv.FormatUint(connection.generation, 10)
	}
	return encodeState(view, nil)
}

func copyPairingRecoveryToBridge(capsule []byte, recovery **C.char, size *C.int) {
	length := len(capsule)
	if length == 0 || length > network.MaxPairingRecoveryBytes {
		return
	}

	*recovery = (*C.char)(C.CBytes(capsule))
	*size = C.int(length)
}

func copyEnrollmentToBridge(data []byte, saved **C.char, size *C.int) error {
	length := len(data)
	if length == 0 || length > network.MaxInvitationBytes {
		return errors.New("saved network enrollment exceeds its bounds")
	}

	*saved = (*C.char)(C.CBytes(data))
	*size = C.int(length)
	return nil
}

func revokeUnsavedEnrollment(ctx context.Context, session *network.Session, saveErr error) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()

	return errors.Join(saveErr, session.SignOut(cleanup))
}

//export DockpipeMobileUnlock
func DockpipeMobileUnlock(origin *C.char, enrollment *C.char, size C.int) *C.char {
	return unlockSavedNetwork(origin, enrollment, size, previewPairingMode == "enabled")
}

//export DockpipeMobileUnlockProduction
func DockpipeMobileUnlockProduction(origin *C.char, enrollment *C.char, size C.int) *C.char {
	return unlockSavedNetwork(origin, enrollment, size, false)
}

func unlockSavedNetwork(origin *C.char, enrollment *C.char, size C.int, allowPreview bool) *C.char {
	connection.Lock()
	defer connection.Unlock()

	if connection.session != nil {
		return result(nil, errors.New("lock the current network before unlocking another"))
	}
	if size <= 0 || size > network.MaxInvitationBytes {
		return result(nil, errors.New("the saved network enrollment is invalid"))
	}

	data := C.GoBytes(unsafe.Pointer(enrollment), size)
	defer clear(data)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	unlock := network.UnlockProduction
	if allowPreview {
		unlock = network.Unlock
	}
	session, environments, err := unlock(ctx, C.GoString(origin), data)
	setMobileSession(session)
	return result(environments, err)
}

//export DockpipeMobileFreeEnrollment
func DockpipeMobileFreeEnrollment(value *C.char, size C.int) {
	if value == nil {
		return
	}

	clear(unsafe.Slice((*byte)(unsafe.Pointer(value)), int(size)))
	C.free(unsafe.Pointer(value))
}

//export DockpipeMobileRefresh
func DockpipeMobileRefresh() *C.char {
	view, err := refreshMobileState()
	return encodeState(view, err)
}

func refreshMobileState() (state, error) {
	connection.Lock()
	session := connection.session
	connection.Unlock()

	if session == nil {
		return state{}, errors.New("sign in to refresh environments")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	environments, err := session.Environments(ctx)
	connection.Lock()
	if connection.session != session {
		view := connectionState(nil)
		connection.Unlock()
		return view, errors.New("the network changed while environments were refreshing")
	}

	expired := errors.Is(err, network.ErrSessionExpired)
	if expired {
		setMobileSession(nil)
	}
	view := connectionState(environments)
	connection.Unlock()

	if expired {
		abandonMobileSession(session)
		session.ClearHostedReviewConnection()
	}
	return view, err
}

func queuedMobileSession(generation uint64) (*network.Session, bool) {
	connection.Lock()
	defer connection.Unlock()

	return connection.session, generation != 0 && generation == connection.generation
}

func abandonMobileSession(session *network.Session) {
	abandonMobileBrowser(session)
	abandonMobileDesktop(session)
	abandonMobileTerminal(session)
}

//export DockpipeMobilePrepareSignOut
func DockpipeMobilePrepareSignOut() *C.char {
	connection.Lock()
	defer connection.Unlock()

	session := connection.session
	if session == nil {
		return encodeState(state{}, nil)
	}

	identity := session.RevocationIdentity()
	return encodeState(state{
		SignOutGeneration:           strconv.FormatUint(connection.generation, 10),
		UnconfirmedRevocationOrigin: identity.Origin,
		UnconfirmedEnrollment:       identity.EnrollmentFingerprint,
		UnconfirmedRevocationHash:   identity.SessionHash,
	}, nil)
}

//export DockpipeMobileSignOut
func DockpipeMobileSignOut(expectedGeneration C.ulonglong) *C.char {
	return endMobileSession(expectedGeneration, false)
}

//export DockpipeMobileLockForBackground
func DockpipeMobileLockForBackground(expectedGeneration C.ulonglong) *C.char {
	return endMobileSession(expectedGeneration, true)
}

func endMobileSession(expectedGeneration C.ulonglong, background bool) *C.char {
	connection.Lock()
	session := connection.session
	if session == nil && expectedGeneration == 0 {
		connection.Unlock()
		return encodeState(state{}, nil)
	}
	if session == nil || expectedGeneration == 0 || connection.generation != uint64(expectedGeneration) {
		response := result(nil, errors.New("the network changed before sign-out started"))
		connection.Unlock()
		return response
	}
	setMobileSession(nil)
	connection.Unlock()

	abandonMobileSession(session)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var err error
	if background {
		err = session.LockForBackground(ctx)
	} else {
		err = session.SignOut(ctx)
	}

	connection.Lock()
	defer connection.Unlock()
	return result(nil, err)
}

//export DockpipeMobileSignOutWithPairingRecovery
func DockpipeMobileSignOutWithPairingRecovery(expectedGeneration C.ulonglong, enrollment *C.char, enrollmentSize C.int, recovery **C.char, recoverySize *C.int) *C.char {
	*recovery = nil
	*recoverySize = 0

	session, err := detachPairingSession(uint64(expectedGeneration))
	if err != nil {
		return encodeState(state{}, err)
	}

	abandonMobileSession(session)
	var data []byte
	if enrollment != nil && enrollmentSize > 0 && enrollmentSize <= network.MaxInvitationBytes {
		data = C.GoBytes(unsafe.Pointer(enrollment), enrollmentSize)
		defer clear(data)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	capsule, err := session.RollbackPairing(ctx, data)
	defer clear(capsule)
	copyPairingRecoveryToBridge(capsule, recovery, recoverySize)

	return encodeState(state{}, err)
}

func detachPairingSession(expectedGeneration uint64) (*network.Session, error) {
	connection.Lock()
	defer connection.Unlock()

	session := connection.session
	if session == nil || expectedGeneration == 0 || connection.generation != expectedGeneration {
		return nil, errors.New("the original pairing session is no longer current. Could not confirm its revocation")
	}

	setMobileSession(nil)
	return session, nil
}

//export DockpipeMobileRetryRevocation
func DockpipeMobileRetryRevocation(origin *C.char, enrollment *C.char, size C.int, enrollmentFingerprint, sessionHash *C.char, preview C.int) *C.char {
	return retryRevocation(origin, enrollment, size, network.MaxInvitationBytes, enrollmentFingerprint, sessionHash, preview, network.RetryRevocationWithPolicy)
}

//export DockpipeMobileRetryPairingRevocation
func DockpipeMobileRetryPairingRevocation(origin *C.char, recovery *C.char, size C.int, enrollmentFingerprint, sessionHash *C.char, preview C.int) *C.char {
	return retryRevocation(origin, recovery, size, network.MaxPairingRecoveryBytes, enrollmentFingerprint, sessionHash, preview, network.RetryPairingRevocationWithPolicy)
}

func retryRevocation(origin, credential *C.char, size C.int, maxSize int, enrollmentFingerprint, sessionHash *C.char, preview C.int,
	retry func(context.Context, string, []byte, string, string, bool) error,
) *C.char {
	connection.Lock()
	defer connection.Unlock()

	if connection.session != nil || credential == nil || size <= 0 || int(size) > maxSize {
		return result(nil, errors.New("retry requires protected enrollment data and a locked app"))
	}

	data := C.GoBytes(unsafe.Pointer(credential), size)
	defer clear(data)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	allowPreview := preview != 0 && previewPairingMode == "enabled"
	err := retry(ctx, C.GoString(origin), data, C.GoString(enrollmentFingerprint), C.GoString(sessionHash), allowPreview)
	return result(nil, err)
}

//export DockpipeMobileFree
func DockpipeMobileFree(value *C.char) {
	C.free(unsafe.Pointer(value))
}

func main() {}
