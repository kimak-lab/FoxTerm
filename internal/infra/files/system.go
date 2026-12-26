package files

import "foxterm/internal/domain/files"

// System reads the files of this computer. It implements files.Reader.
type System struct{}

func (System) List(dir, path string) (files.Listing, error) { return List(dir, path) }

func (System) Read(dir, path string, reveal bool) (files.File, error) { return Read(dir, path, reveal) }

func (System) IsFile(dir, path string) bool { return IsFile(dir, path) }

func (System) Folders(path, child string) (files.Folder, error) { return listFolder(path, child) }
