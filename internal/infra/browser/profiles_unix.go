//go:build !windows

package browser

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// makePrivate creates a folder that only its owner can open.
func makePrivate(folder string) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	return os.Chmod(folder, 0o700)
}

// inUse reports whether the browser of the profile in root runs. Chromium locks a profile with a link
// that names its computer and process, "host-1234". The link stays when the browser crashes or is
// killed. Whatever cannot be told counts as in use.
func inUse(root *os.Root, id string) bool {
	lock, err := root.Readlink(filepath.Join(id, "SingletonLock"))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	} else if err != nil {
		return true
	}
	dash := strings.LastIndexByte(lock, '-')
	if dash < 0 {
		return true
	}
	pid, err := strconv.Atoi(lock[dash+1:])
	if err != nil || pid <= 0 {
		return true
	}
	// Another computer can share the home folder. Its processes cannot be seen from here.
	if host, err := os.Hostname(); err != nil || host != lock[:dash] {
		return true
	}
	// An error means that there is no such process, or that it is one of another user.
	return syscall.Kill(pid, 0) == nil && holds(pid, id)
}
