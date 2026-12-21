//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockSyncFile(file *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, syncLockWindowsOverlapped())
	// The Windows writer treats a failed attempt as busy. Diagnostics
	// distinguish contention from a failed probe in syncLockState.
	return err == nil, nil
}

func unlockSyncFile(file *os.File) error {
	return windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, syncLockWindowsOverlapped())
}

func syncLockWindowsOverlapped() *windows.Overlapped {
	return &windows.Overlapped{}
}
