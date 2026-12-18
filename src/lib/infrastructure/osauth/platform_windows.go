//go:build windows && (amd64 || arm64)

package osauth

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wtsSessionInfoEx   = 25
	wtsSessionLocked   = 0
	wtsSessionUnlocked = 1
)

var (
	wtsQuerySessionInformation = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")
	kernelClock                = windows.NewLazySystemDLL("kernel32.dll")
	getTickCount64             = kernelClock.NewProc("GetTickCount64")
	queryUnbiasedInterruptTime = kernelClock.NewProc("QueryUnbiasedInterruptTime")
)

// The Level 1 WTSINFOEXW data union is eight-byte aligned on amd64 and arm64.
// Only the identity and state fields are needed. The returned byte count is
// checked before the prefix is read.
type windowsSessionInfoPrefix struct {
	Level     uint32
	_         uint32
	SessionID uint32
	State     uint32
	Flags     int32
}

type windowsPlatform struct {
	service        bool
	activeConsole  func() uint32
	consoleLock    func(uint32) (bool, bool)
	processSession func(uint32, *uint32) error
	boundConsole   atomic.Uint32
	sleepMutex     sync.Mutex
	sleep          suspendTracker
}

func New() (Platform, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return nil, err
	}
	return &windowsPlatform{
		service:        session == 0,
		activeConsole:  windows.WTSGetActiveConsoleSessionId,
		consoleLock:    consoleLockForSession,
		processSession: windows.ProcessIdToSessionId,
	}, nil
}

type consolePromptKey struct{}

// WithConsolePrompt binds the service's one-shot rendezvous to this specific
// authenticated IPC exchange. No result is taken from a SecurityRequest.
func WithConsolePrompt(ctx context.Context, prompt func(context.Context) error) context.Context {
	return context.WithValue(ctx, consolePromptKey{}, prompt)
}

func (platform *windowsPlatform) Authenticate(ctx context.Context, peerPID int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if peerPID <= 0 || uint64(peerPID) > math.MaxUint32 {
		return errors.New("a verified local process is required for Windows Hello")
	}
	if !platform.service {
		if err := requireWindowsUnlockSession(peerPID); err != nil {
			return err
		}
		if err := requestWindowsHello(ctx, peerPID); err != nil {
			return err
		}
		if err := requireWindowsUnlockSession(peerPID); err != nil {
			return err
		}
		return ctx.Err()
	}

	// Session zero has no desktop. Pin the kernel-authenticated caller's
	// console across both checks and the service-owned helper exchange.
	var session uint32
	if err := platform.processSession(uint32(peerPID), &session); err != nil {
		return err
	}
	prompt, _ := ctx.Value(consolePromptKey{}).(func(context.Context) error)
	if err := authenticateConsole(ctx, session, platform.activeConsole, platform.consoleLock, prompt); err != nil {
		return err
	}
	platform.boundConsole.Store(session)
	return ctx.Err()
}

// Only the process displaying Hello may use its own interactive desktop.
func requireWindowsUnlockSession(peerPID int) error {
	if peerPID <= 0 || uint64(peerPID) > math.MaxUint32 {
		return errors.New("a verified local process is required for Windows Hello")
	}
	var peerSession, localSession uint32
	if windows.ProcessIdToSessionId(uint32(peerPID), &peerSession) != nil ||
		windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &localSession) != nil ||
		localSession != peerSession {
		return errors.New("the requesting app must share the Windows Hello desktop")
	}
	locked, known := consoleLockForSession(peerSession)
	if locked || !known {
		return errors.New("unlock the Windows desktop and try remote access again")
	}
	return nil
}

func (*windowsPlatform) SecurityDirectory() (string, error) { return securityDirectory() }

func (platform *windowsPlatform) Snapshot(ctx context.Context) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}

	snapshot := Snapshot{Locked: true}
	generation, err := platform.SuspendGeneration()
	if err == nil {
		snapshot.SleepGeneration, snapshot.SleepKnown = generation, true
	}

	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if platform.service {
		session := platform.activeConsole()
		if bound := platform.boundConsole.Load(); bound != 0 && bound != session {
			platform.boundConsole.CompareAndSwap(bound, 0)
			return snapshot, errors.New("active Windows console changed")
		}
		snapshot.Locked, snapshot.LockKnown = platform.consoleLock(session)
		if !snapshot.LockKnown {
			return snapshot, errors.New("active Windows console state unavailable")
		}
	} else {
		snapshot.Locked, snapshot.LockKnown = windowsConsoleLock()
	}
	if !snapshot.LockKnown || !snapshot.SleepKnown {
		snapshot.Detail = "Active Windows console lock or sleep state is unavailable."
	}
	return snapshot, ctx.Err()
}

func windowsConsoleLock() (locked bool, known bool) {
	var session uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil ||
		session == 0 || session == math.MaxUint32 || session != windows.WTSGetActiveConsoleSessionId() {
		return true, false
	}
	return consoleLockForSession(session)
}

func consoleLockForSession(session uint32) (locked bool, known bool) {
	if session == 0 || session == math.MaxUint32 || session != windows.WTSGetActiveConsoleSessionId() {
		return true, false
	}
	if wtsQuerySessionInformation.Find() != nil {
		return true, false
	}

	var information *windowsSessionInfoPrefix
	var size uint32
	result, _, _ := wtsQuerySessionInformation.Call(0, uintptr(session), wtsSessionInfoEx,
		uintptr(unsafe.Pointer(&information)), uintptr(unsafe.Pointer(&size)))
	if information != nil {
		defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(information)))
	}
	if result == 0 || information == nil || uintptr(size) < unsafe.Sizeof(*information) ||
		session != windows.WTSGetActiveConsoleSessionId() {
		return true, false
	}

	return information.consoleLock(session)
}

func (information windowsSessionInfoPrefix) consoleLock(session uint32) (locked bool, known bool) {
	if information.Level != 1 || information.SessionID != session || information.State != windows.WTSActive {
		return true, false
	}
	switch information.Flags {
	case wtsSessionLocked:
		return true, true
	case wtsSessionUnlocked:
		return false, true
	default:
		return true, false
	}
}

func (platform *windowsPlatform) SuspendGeneration() (uint64, error) {
	platform.sleepMutex.Lock()
	defer platform.sleepMutex.Unlock()

	if getTickCount64.Find() != nil || queryUnbiasedInterruptTime.Find() != nil {
		return 0, errors.New("Windows suspend-aware clocks are unavailable")
	}

	// Bracket the working-state sample with elapsed-time reads. If suspension or
	// scheduling spans the reads, leave this observation unknown.
	before, _, _ := getTickCount64.Call()
	var unbiasedTicks uint64
	result, _, _ := queryUnbiasedInterruptTime.Call(uintptr(unsafe.Pointer(&unbiasedTicks)))
	after, _, _ := getTickCount64.Call()
	if result == 0 || after < before || after-before > 50 || uint64(after) > math.MaxInt64/uint64(time.Millisecond) ||
		unbiasedTicks > math.MaxInt64/uint64(100*time.Nanosecond) {
		return 0, errors.New("Windows suspend-aware clock sample is unavailable or inconsistent")
	}

	suspended := time.Duration(after)*time.Millisecond - time.Duration(unbiasedTicks)*100*time.Nanosecond
	if suspended < -50*time.Millisecond {
		return 0, errors.New("Windows suspend-aware clocks returned inconsistent values")
	}
	return platform.sleep.observe(max(suspended, 0)), nil
}
