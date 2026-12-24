package host

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"foxterm/internal/remote/api"
)

// maxFolders limits an answer. A folder with more can still be entered as text.
const maxFolders = 2000

// drives stands for the list of drives, which is above all folders on Windows.
const drives = "/"

// listFolder returns the names of the folders in a folder, for choosing one from another computer. It
// shows no files, and opens no dialog on this computer.
func listFolder(a api.FolderArgs) (api.Folder, error) {
	path := a.Path
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return api.Folder{}, err
		}
		path = home
	}
	if a.Child != "" {
		if filepath.IsAbs(a.Child) { // a drive
			path = a.Child
		} else {
			path = filepath.Join(path, a.Child)
		}
	}
	if path == drives {
		if list := listDrives(); list != nil {
			return api.Folder{Path: drives, Folders: list}, nil
		}
	}
	if !filepath.IsAbs(path) {
		return api.Folder{}, errors.New("Enter the full path of a folder.")
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		return api.Folder{}, err
	}
	out := api.Folder{Path: path, Parent: filepath.Dir(path), Folders: []string{}}
	if out.Parent == path {
		out.Parent = ""
		if listDrives() != nil {
			out.Parent = drives
		}
	}
	for _, e := range entries {
		name := e.Name()
		// Another name would arrive than the one that was sent.
		if strings.HasPrefix(name, ".") || !utf8.ValidString(name) {
			continue
		}
		if !e.IsDir() {
			// A link can lead to a folder.
			if e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if st, err := os.Stat(filepath.Join(path, name)); err != nil || !st.IsDir() {
				continue
			}
		}
		if len(out.Folders) == maxFolders {
			out.More = true
			break
		}
		out.Folders = append(out.Folders, name)
	}
	slices.SortStableFunc(out.Folders, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out, nil
}
