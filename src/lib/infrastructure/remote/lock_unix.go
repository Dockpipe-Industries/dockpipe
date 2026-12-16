//go:build linux || darwin

package remote

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"dockpipe/src/lib/infrastructure"
)

// BrokerLockHeld samples the serving process lock without creating it or
// changing registration state. Only contention counts as a live holder.
func BrokerLockHeld(root string) bool {
	file, err := os.OpenFile(filepath.Join(root, "broker.lock"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	return errors.Is(syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

func Lock(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, errors.New("another remote process owns this state directory")
	}
	return func() { _ = file.Close() }, nil
}

// Serialize short private state updates across processes. Validate the opened
// file before taking ownership of its advisory lock.
func lockPrivateBrokerFile(root, name string) (func(), error) {
	if err := infrastructure.ValidatePrivatePath(root, true); err != nil {
		return nil, err
	}
	path := filepath.Join(root, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			_ = file.Close()
		}
	}()
	if err := infrastructure.ValidatePrivatePath(path, false); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, os.ErrInvalid
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	failed = false
	return func() { _ = file.Close() }, nil
}
