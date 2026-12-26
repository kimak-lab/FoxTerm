// Package socket is where the app listens for the mcp and hook processes, and what makes it the only instance.
package socket

import (
	"cmp"
	"errors"
	"net"
	"os"
	"path/filepath"
)

// StorePath returns the location of the project list, separate for each instance.
func StorePath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, instance(), "projects.json"), nil
}

const socketName = "control.sock"

func instance() string {
	return cmp.Or(os.Getenv("FOXTERM_SOCKET"), "foxterm")
}

// Path returns the location of the socket, in a folder only its owner can open.
func Path() (string, error) {
	dir, err := socketFolder()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, socketName), nil
}

// Find returns the locations of the socket and of the one for other computers, without
// creating anything. The app only opens the second one while remote access is on.
func Find() (control, remote string, err error) {
	dir, err := socketFolder()
	return filepath.Join(dir, socketName), filepath.Join(dir, "remote.sock"), err
}

func socketFolder() (string, error) {
	base := cmp.Or(os.Getenv("XDG_RUNTIME_DIR"), runtimeDir())
	if base == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		base = cache
	}
	return filepath.Join(base, instance()), nil
}

// Listen takes the single-instance lock and then opens the socket. ok is false if
// another instance already holds the lock.
func Listen(path string) (l net.Listener, ok bool, err error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if ok, err := tryLock(lock); !ok {
		lock.Close()
		return nil, false, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		lock.Close()
		return nil, false, err
	}
	l, err = net.Listen("unix", path)
	if err != nil {
		lock.Close()
		return nil, false, err
	}
	return &lockedListener{l, lock}, true, nil
}

// lockedListener holds the single-instance lock while the socket is open.
type lockedListener struct {
	net.Listener
	lock *os.File
}

func (l *lockedListener) Close() error {
	return errors.Join(l.Listener.Close(), l.lock.Close())
}
