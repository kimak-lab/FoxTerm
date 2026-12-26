package files

import (
	"cmp"
	"path/filepath"
)

// Locate returns the whole path of a file or folder of the project in dir, for a program of the user that opens
// it. It is refused where List and Read are. The links in name stay, because the program shows the path. An empty
// name is dir itself.
func Locate(dir, name string, folder bool) (string, error) {
	name = cmp.Or(name, ".")
	root, resolved, _, err := resolve(dir, name)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Lstat(resolved)
	if err != nil {
		return "", fail(err)
	}
	if err := checkType(info, folder); err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.FromSlash(name)), nil
}
