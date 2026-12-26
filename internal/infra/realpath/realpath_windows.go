// Package realpath returns the path of a file without links.
package realpath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Resolve returns the path of an existing file or folder without links, junctions included.
//
// filepath.EvalSymlinks does not follow junctions, and fails on a path that goes through one. A drive
// stays as it is, also one that stands for a folder or a network share.
func Resolve(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return filepath.EvalSymlinks(path)
	}
	path = filepath.Clean(path)
	for range 255 {
		next, ok := followFirst(path)
		if !ok {
			// No link is left. This writes the names as Windows stores them, or says why it cannot.
			return filepath.EvalSymlinks(path)
		}
		path = next
	}
	return "", errors.New("too many links")
}

// followFirst replaces the first link or junction of a path with where it leads. ok is false if there
// is none that can be followed.
func followFirst(path string) (next string, ok bool) {
	volume := filepath.VolumeName(path)
	at, rest := volume+`\`, strings.TrimPrefix(path[len(volume):], `\`)
	for rest != "" {
		var name string
		name, rest, _ = strings.Cut(rest, `\`)
		parent := at
		at = filepath.Join(at, name)
		info, err := os.Lstat(at)
		if err != nil {
			break
		}
		// To Go, a junction is irregular, and not a symlink.
		if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			continue
		}
		// Other irregular files, such as folders of a cloud, lead nowhere. A volume that is mounted
		// in a folder has no other path.
		target, err := os.Readlink(at)
		if err != nil || strings.HasPrefix(target, `\\?\Volume{`) {
			continue
		}
		switch {
		case filepath.IsAbs(target):
		case strings.HasPrefix(target, `\`): // from the root of the same drive
			target = volume + target
		default:
			target = filepath.Join(parent, target)
		}
		return filepath.Join(target, rest), true
	}
	return path, false
}
