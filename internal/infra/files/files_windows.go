package files

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// openRoot opens the project folder. No file in a folder can make this wait here.
func openRoot(dir string) (*os.Root, error) { return os.OpenRoot(dir) }

// portable reports whether a name leads where it says. Windows drops dots and spaces at the end of a
// name, so ".env." would open .env under another name.
func portable(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if part != "." && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
			return false
		}
	}
	return true
}

// openResolved opens a folder, or else a regular file, by its path without links. A link that was put
// there after the check is followed, inside the project: secretAsOpened looks at where it led.
func openResolved(root *os.Root, name string, dir bool) (*os.File, fs.FileInfo, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, fail(err)
	}
	return opened(f, dir)
}

// secretAsOpened reports whether an open file has to be covered because of what Windows says that it
// is: a file can also be opened with its short name, such as ENV~1.
func secretAsOpened(root *os.Root, f *os.File, resolved string) bool {
	folder, err := root.Open(".")
	if err != nil {
		return true
	}
	defer folder.Close()
	folderName, err := realName(folder)
	if err != nil {
		return true
	}
	name, err := realName(f)
	return coveredAsOpened(folderName, name, err, resolved)
}

// A variable for the tests.
var finalPathName = windows.GetFinalPathNameByHandle

// realName returns the path of an open file as Windows stores it, without the drive.
func realName(f *os.File) (string, error) {
	// VOLUME_NAME_NONE, which also works on volumes without a drive letter.
	const noVolume = 0x4
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := finalPathName(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), noVolume)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return filepath.ToSlash(windows.UTF16ToString(buf[:n])), nil
		}
		buf = make([]uint16, n)
	}
}
