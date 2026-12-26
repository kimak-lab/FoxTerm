// Package files is what the files panel shows of a project: folders, files, and what changes in them. How they
// are read is in the package of the same name in infra.
package files

import "errors"

const (
	// MaxSize is how many bytes of a file are returned at most.
	MaxSize = 2 << 20
	// MaxEntries is how many entries of a folder are returned at most.
	MaxEntries = 5000
)

var (
	ErrPath      = errors.New("This path is not inside the project folder.")
	ErrNotFile   = errors.New("This is not a regular file.")
	ErrNotFolder = errors.New("This is not a folder.")
)

// ErrHidden means that the path is in a folder that Hide was called with.
var ErrHidden = errors.New("FoxTerm does not show what is in the folder with its browser profiles.")

// Entry is one file or folder in a folder. A link to a folder of the project is a folder too.
type Entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

// Listing is the content of one folder.
type Listing struct {
	// Entries has the folders first, each group sorted by name.
	Entries []Entry `json:"entries"`
	// Truncated tells that the folder has entries that are not here.
	Truncated bool `json:"truncated"`
}

// File is what one file has to show. It has no text if it is binary, or secret and not asked for.
type File struct {
	Text string `json:"text"`
	// Size is that of the whole file, in bytes.
	Size int64 `json:"size"`
	// Truncated tells that Text is only the start of the file.
	Truncated bool `json:"truncated"`
	Binary    bool `json:"binary"`
	// Replaced tells that the file is not UTF-8, so Text has U+FFFD where it has other bytes.
	Replaced bool `json:"replaced"`
	// Secret tells that the name is one of a file that usually holds secrets. That is only a guess
	// from the name: other files can hold secrets too.
	Secret bool `json:"secret"`
	// LinkedTo is the path of the file that was read if links led there from the path that was
	// asked for, else empty. It tells when a path stands for another file than it did before.
	LinkedTo string `json:"linkedTo"`
}

// Found is the files of a project, to search by name.
type Found struct {
	// Files are paths relative to the project folder. The ones in folders higher up come first.
	Files []string `json:"files"`
	// Truncated tells that the project has files that are not here: there are too many, or looking
	// for them took too long.
	Truncated bool `json:"truncated"`
}

// Change says that a watched folder or file is not as it was.
type Change struct {
	Path string `json:"path"`
	// Folder tells that Path was watched as a folder, else as a file.
	Folder bool `json:"folder"`
	// Gone tells that there is no folder or file to read there anymore.
	Gone bool `json:"gone"`
}
