package config

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockFileFLock(f *os.File) error {
	var lockfileOverlapped windows.Overlapped
	return windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK,
		0,
		1,
		0,
		&lockfileOverlapped,
	)
}

func unlockFileFLock(f *os.File) error {
	var lockfileOverlapped windows.Overlapped
	return windows.UnlockFileEx(
		windows.Handle(f.Fd()),
		0,
		1,
		0,
		&lockfileOverlapped,
	)
}
