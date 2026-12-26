//go:build !windows

package socket

import (
	"errors"
	"os"
	"syscall"
)

// tryLock locks the file until it is closed. ok is false without an error if it is already locked.
func tryLock(f *os.File) (ok bool, err error) {
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
