//go:build windows && (amd64 || arm64)

package osauth

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	helloRuntimeClass = "Windows.Security.Credentials.UI.UserConsentVerifier"
	helloPrompt       = "Verify your identity to unlock remote access in Dockpipe."

	winRTSingleThreaded = 0
	winRTAsyncStarted   = 0
	winRTAsyncCompleted = 1
	winRTAsyncCanceled  = 2
	winRTAsyncError     = 3
)

var (
	winRT                      = windows.NewLazySystemDLL("combase.dll")
	roInitialize               = winRT.NewProc("RoInitialize")
	roUninitialize             = winRT.NewProc("RoUninitialize")
	roGetActivationFactory     = winRT.NewProc("RoGetActivationFactory")
	windowsCreateString        = winRT.NewProc("WindowsCreateString")
	windowsDeleteString        = winRT.NewProc("WindowsDeleteString")
	userConsentVerifierInterop = windows.GUID{Data1: 0x39e050c3, Data2: 0x4e74, Data3: 0x441a, Data4: [8]byte{0x8d, 0xc0, 0xb8, 0x11, 0x04, 0xdf, 0x94, 0x9c}}
	winRTAsyncInfo             = windows.GUID{Data1: 0x00000036, Data2: 0, Data3: 0, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	// Parameterized WinRT IID for IAsyncOperation<UserConsentVerificationResult>.
	helloAsyncOperation = windows.GUID{Data1: 0xfd596ffd, Data2: 0x2318, Data3: 0x558f, Data4: [8]byte{0x9d, 0xbe, 0xd2, 0x1d, 0xf4, 0x37, 0x64, 0xa5}}
)

// The first six slots are IUnknown and IInspectable, in Windows ABI order.
type inspectableVTable struct {
	queryInterface uintptr
	addRef         uintptr
	release        uintptr
	getIids        uintptr
	getClassName   uintptr
	getTrustLevel  uintptr
}

type consentVerifier struct {
	vtable *struct {
		inspectableVTable
		requestVerificationForWindowAsync uintptr
	}
}

type consentOperation struct {
	vtable *struct {
		inspectableVTable
		putCompleted uintptr
		getCompleted uintptr
		getResults   uintptr
	}
}

type asyncInfo struct {
	vtable *struct {
		inspectableVTable
		getID        uintptr
		getStatus    uintptr
		getErrorCode uintptr
		cancel       uintptr
		close        uintptr
	}
}

func requestWindowsHello(ctx context.Context, peerPID int) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	result, _, _ := roInitialize.Call(winRTSingleThreaded)
	if err := windowsHelloHRESULT("start Windows Runtime", result); err != nil {
		return err
	}
	defer roUninitialize.Call()

	class, err := windowsRuntimeString(helloRuntimeClass)
	if err != nil {
		return err
	}
	defer windowsDeleteString.Call(class)

	var verifier *consentVerifier
	result, _, _ = roGetActivationFactory.Call(class, uintptr(unsafe.Pointer(&userConsentVerifierInterop)), uintptr(unsafe.Pointer(&verifier)))
	if int32(result) < 0 || verifier == nil {
		return errors.New("Windows Hello is unavailable for this Windows session")
	}
	defer syscall.SyscallN(verifier.vtable.release, uintptr(unsafe.Pointer(verifier)))

	message, err := windowsRuntimeString(helloPrompt)
	if err != nil {
		return err
	}
	defer windowsDeleteString.Call(message)

	if err := ctx.Err(); err != nil {
		return err
	}

	window, err := newWindowsHelloWindow()
	if err != nil {
		return err
	}
	defer helloDestroyWindow.Call(window)

	session, stopWatching, err := watchWindowsHelloSession(window)
	if err != nil {
		return err
	}
	defer stopWatching()

	if err := requireWindowsUnlockSession(peerPID); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	var operation *consentOperation
	result, _, _ = syscall.SyscallN(verifier.vtable.requestVerificationForWindowAsync, uintptr(unsafe.Pointer(verifier)),
		window, message, uintptr(unsafe.Pointer(&helloAsyncOperation)), uintptr(unsafe.Pointer(&operation)))
	if err := windowsHelloHRESULT("open Windows Hello", result); err != nil {
		return err
	}
	if operation == nil {
		return errors.New("Windows Hello did not return a verification request")
	}
	defer syscall.SyscallN(operation.vtable.release, uintptr(unsafe.Pointer(operation)))

	return operation.await(ctx, window, session)
}

func (operation *consentOperation) await(ctx context.Context, window uintptr, session *windowsHelloSession) error {
	var info *asyncInfo
	handle := uintptr(unsafe.Pointer(operation))
	result, _, _ := syscall.SyscallN(operation.vtable.queryInterface, handle,
		uintptr(unsafe.Pointer(&winRTAsyncInfo)), uintptr(unsafe.Pointer(&info)))
	if err := windowsHelloHRESULT("read Windows Hello progress", result); err != nil {
		return err
	}
	if info == nil {
		return errors.New("Windows Hello did not return verification progress")
	}

	infoHandle := uintptr(unsafe.Pointer(info))
	var status uint32
	defer func() {
		if status == winRTAsyncStarted {
			syscall.SyscallN(info.vtable.cancel, infoHandle)
		} else {
			syscall.SyscallN(info.vtable.close, infoHandle)
		}
		syscall.SyscallN(info.vtable.release, infoHandle)
	}()

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !pumpWindowsHelloWindow(window) {
			return errors.New("Windows Hello verification was cancelled")
		}
		if session.changed.Load() {
			return errors.New("The Windows session changed during verification. Unlock the desktop and try again")
		}

		result, _, _ := syscall.SyscallN(info.vtable.getStatus, infoHandle, uintptr(unsafe.Pointer(&status)))
		if err := windowsHelloHRESULT("read Windows Hello progress", result); err != nil {
			return err
		}

		switch status {
		case winRTAsyncCompleted:
			var verification int32
			result, _, _ = syscall.SyscallN(operation.vtable.getResults, handle, uintptr(unsafe.Pointer(&verification)))
			if err := windowsHelloHRESULT("read Windows Hello verification", result); err != nil {
				return err
			}

			if err := ctx.Err(); err != nil {
				return err
			}
			if !pumpWindowsHelloWindow(window) || session.changed.Load() {
				return errors.New("The Windows session changed during verification. Unlock the desktop and try again")
			}

			return windowsHelloVerification(verification)
		case winRTAsyncCanceled:
			return errors.New("Windows Hello verification was cancelled")
		case winRTAsyncError:
			return errors.New("Windows Hello could not complete verification")
		case winRTAsyncStarted:
		default:
			return errors.New("Windows Hello returned an unknown verification status")
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func windowsRuntimeString(value string) (uintptr, error) {
	buffer, err := windows.UTF16FromString(value)
	if err != nil {
		return 0, err
	}

	var handle uintptr
	result, _, _ := windowsCreateString.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)-1), uintptr(unsafe.Pointer(&handle)))
	return handle, windowsHelloHRESULT("create Windows Runtime string", result)
}

func windowsHelloHRESULT(action string, value uintptr) error {
	if int32(value) < 0 {
		return fmt.Errorf("%s failed (Windows error 0x%08x)", action, uint32(value))
	}

	return nil
}

func windowsHelloVerification(value int32) error {
	switch value {
	case 0: // Verified
		return nil
	case 1, 2: // DeviceNotPresent, NotConfiguredForUser
		return errors.New("Set up Windows Hello in Windows sign-in options, then try again")
	case 3: // DisabledByPolicy
		return errors.New("Windows policy does not allow Windows Hello verification")
	case 4: // DeviceBusy
		return errors.New("Windows Hello is busy. Wait a moment, then try again")
	case 5: // RetriesExhausted
		return errors.New("Windows Hello could not verify your identity")
	case 6: // Canceled
		return errors.New("Windows Hello verification was cancelled")
	default:
		return errors.New("Windows Hello returned an unknown verification result")
	}
}
