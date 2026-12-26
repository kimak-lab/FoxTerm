//go:build !windows

// Package realpath returns the path of a file without links.
package realpath

import "path/filepath"

// Resolve returns the path of an existing file or folder without links.
func Resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }
