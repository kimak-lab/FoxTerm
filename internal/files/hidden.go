package files

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"foxterm/internal/realpath"
)

// ErrHidden means that the path is in a folder that Hide was called with.
var ErrHidden = errors.New("FoxTerm does not show what is in the folder with its browser profiles.")

var hidden []string

// Hide keeps the files panel out of folder: nothing in it is listed, read, or watched, also if it is
// in a project, as it is when the home folder is one. Only its name shows in the folder above. Call it
// before anything else of this package is used. The folder does not have to exist yet.
//
// Like the covering of secret files, this keeps what is in it from being shown by accident. It is not
// a security boundary: whoever can run programs as the user can read the folder.
func Hide(folder string) { hidden = append(hidden, folder) }

// hiddenFolders returns the hidden folders that exist.
func hiddenFolders() ([]fs.FileInfo, error) {
	var folders []fs.FileInfo
	for _, folder := range hidden {
		if info, err := os.Stat(folder); err == nil {
			folders = append(folders, info)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fail(err)
		}
	}
	return folders, nil
}

// isHidden reports whether the path without links, in the project folder dir that root has open, is
// in a hidden folder. It compares the folders themselves, not their names, which can be spelled in
// more than one way.
func isHidden(root *os.Root, dir, resolved string) (bool, error) {
	folders, err := hiddenFolders()
	if err != nil || len(folders) == 0 {
		return false, err
	}
	is := func(info fs.FileInfo) bool {
		return slices.ContainsFunc(folders, func(folder fs.FileInfo) bool { return os.SameFile(folder, info) })
	}

	// The project itself can be in a hidden folder, also through a link.
	above, err := realpath.Resolve(dir)
	if err != nil {
		above = filepath.Clean(dir)
	}
	for {
		info, err := os.Stat(above)
		if err != nil {
			return false, fail(err)
		}
		if is(info) {
			return true, nil
		}
		if filepath.Dir(above) == above {
			break
		}
		above = filepath.Dir(above)
	}

	if resolved == "." {
		return false, nil
	}
	next := ""
	for part := range strings.SplitSeq(resolved, "/") {
		next = path.Join(next, part)
		// Stat, because on Windows a junction is followed when the path is opened.
		info, err := root.Stat(next)
		if err != nil {
			return false, fail(err)
		}
		if is(info) {
			return true, nil
		}
	}
	return false, nil
}
