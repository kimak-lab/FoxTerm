//go:build !windows

package files

import (
	"io/fs"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"foxterm/internal/domain/files"
)

// openRoot opens the project folder. With the separator at the end, only a folder is opened: opening
// a pipe that has taken its place would wait for a writer.
func openRoot(dir string) (*os.Root, error) {
	if dir == "" {
		return nil, fs.ErrNotExist
	}
	return os.OpenRoot(dir + "/")
}

// portable reports whether a name leads where it says. It always does here.
func portable(string) bool { return true }

// openResolved opens a folder, or else a regular file, by its path without links. It follows none, so
// that a link that was put there after the check cannot lead to another file. os.Root would follow it.
func openResolved(root *os.Root, name string, dir bool) (*os.File, fs.FileInfo, error) {
	folder, err := root.Open(".")
	if err != nil {
		return nil, nil, fail(err)
	}
	defer folder.Close()
	parts := strings.Split(name, "/")
	parent := int(folder.Fd())
	for _, part := range parts[:len(parts)-1] {
		next, err := openat(parent, part, unix.O_DIRECTORY)
		if parent != int(folder.Fd()) {
			unix.Close(parent)
		}
		if err != nil {
			return nil, nil, fail(err)
		}
		parent = next
	}
	if parent != int(folder.Fd()) {
		defer unix.Close(parent)
	}

	last := parts[len(parts)-1]
	// A pipe or device is better not opened at all, because opening one can already have effects.
	var st unix.Stat_t
	if err := unix.Fstatat(parent, last, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, nil, fail(err)
	}
	switch kind := st.Mode & unix.S_IFMT; {
	case dir && kind != unix.S_IFDIR:
		return nil, nil, files.ErrNotFolder
	case !dir && kind != unix.S_IFREG:
		return nil, nil, files.ErrNotFile
	}
	return openChecked(parent, last, dir)
}

// openChecked opens one name in an open folder, and checks what it got: it may not be what it was a
// moment ago. So opening must not wait, as it would for a pipe.
func openChecked(parent int, name string, dir bool) (*os.File, fs.FileInfo, error) {
	fd, err := openat(parent, name, unix.O_NONBLOCK)
	if err != nil {
		return nil, nil, fail(err)
	}
	// The name of the file is not used.
	return opened(os.NewFile(uintptr(fd), "project file"), dir)
}

// openat opens a name in an open folder for reading, unless it is a link.
func openat(parent int, name string, flags int) (int, error) {
	for {
		fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

// secretAsOpened is only needed where opening can lead elsewhere than the name says.
func secretAsOpened(*os.Root, *os.File, string) bool { return false }
