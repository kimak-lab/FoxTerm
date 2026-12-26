package files

// Reader reads the folders and files of this computer. dir is the folder of a project, and path is separated
// by "/" and never leads out of it.
type Reader interface {
	// List returns the content of one folder.
	List(dir, path string) (Listing, error)
	// Read returns one file. The text of a file that may have secrets is only read with reveal.
	Read(dir, path string, reveal bool) (File, error)
	// IsFile reports whether there is a file that Read can return.
	IsFile(dir, path string) bool
	// Folders returns the names of the folders in any folder, or in its child, for choosing one. Without a
	// path, it is the home folder of the user.
	Folders(path, child string) (Folder, error)
}

// Folder is a folder that the user can choose, or look for one in.
type Folder struct {
	Path string `json:"path"`
	// Parent is empty at the top.
	Parent string `json:"parent"`
	// Folders are the names of the folders in it, without hidden ones.
	Folders []string `json:"folders"`
	// More means that some were left out.
	More bool `json:"more"`
}

// Watcher tells what changes in the files that the user sees.
type Watcher interface {
	// Watch replaces what is watched by some folders and files of the folder dir, and calls report with
	// what has changed.
	Watch(dir string, folders, names []string, report func([]Change))
	Stop()
}
