// Package storage keeps what FoxTerm saves in files.
package storage

import (
	"errors"
	"os"
	"path/filepath"

	"foxterm/internal/domain/store"
)

// File is the path of a file. It implements store.File.
type File string

// At is the file at path, or nil if path is empty.
func At(path string) store.File {
	if path == "" {
		return nil
	}
	return File(path)
}

func (f File) Read() ([]byte, error) { return os.ReadFile(string(f)) }

func (f File) Write(body []byte) error { return WriteFile(string(f), body) }

func (f File) SetAside() (string, error) {
	to := string(f) + ".corrupt"
	return to, os.Rename(string(f), to)
}

// WriteFile replaces the file atomically, so that it is never left half-written.
func WriteFile(path string, body []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
