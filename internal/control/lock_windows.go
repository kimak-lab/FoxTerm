package control

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// errRefused means that nothing listens on the socket.
const errRefused = windows.WSAECONNREFUSED

// tryLock locks the file until it is closed. ok is false without an error if it is already locked.
func tryLock(f *os.File) (ok bool, err error) {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	err = windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}
