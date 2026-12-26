// Package programs finds programs that the user has installed, and starts them apart from FoxTerm: they belong
// to the user, and keep running when FoxTerm ends.
package programs

import (
	"os/exec"
	"path/filepath"
	"slices"

	"foxterm/internal/infra/realpath"
)

// Runnable reports whether there is a program at path.
func Runnable(path string) bool {
	_, err := exec.LookPath(path)
	return err == nil
}

// InPath returns the programs with one of the names in the folders of pathList, which is a PATH, in its order.
//
// The avoid folders are the ones of the projects. Agents can write there, so a program that PATH finds in one of
// them is not one of the user.
func InPath(names []string, pathList string, avoid []string) (found []string) {
	for _, folder := range filepath.SplitList(pathList) {
		// A relative folder depends on where FoxTerm was started.
		if !filepath.IsAbs(folder) {
			continue
		}
		for _, name := range names {
			if path := filepath.Join(folder, name); Runnable(path) && !inAny(path, avoid) {
				found = append(found, path)
			}
		}
	}
	return found
}

// inAny reports whether path, or what it links to, is in one of the folders.
func inAny(path string, folders []string) bool {
	return slices.ContainsFunc(folders, func(folder string) bool {
		return In(path, folder) || In(Resolve(path), Resolve(folder))
	})
}

// In reports whether path is folder, or something in it, going by the names only.
func In(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

// Resolve follows the links in path. It returns path itself if that fails.
func Resolve(path string) string {
	if real, err := realpath.Resolve(path); err == nil {
		return real
	}
	return path
}
