package session

import (
	"path/filepath"
	"runtime"
	"strings"
)

// SamePath compares clean paths. Windows ignores the case of letters. macOS usually does too, but
// that depends on the disk.
func SamePath(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// InFolder reports whether path is folder or something in it.
func InFolder(path, folder string) bool {
	const separator = string(filepath.Separator)
	prefix := strings.TrimSuffix(folder, separator) + separator
	return SamePath(path, folder) || len(path) > len(prefix) && SamePath(path[:len(prefix)], prefix)
}
