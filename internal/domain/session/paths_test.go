package session

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestInFolder(t *testing.T) {
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	for _, c := range []struct {
		path, folder string
		want         bool
	}{
		{"shop", "shop", true},
		{"shop/api", "shop", true},
		{"shop 2", "shop", false},
		{"", "shop", false},
		{"shop", "", true},
		{"", "", true},
		{"SHOP/api", "shop", runtime.GOOS == "windows"},
		{"SHOP", "shop", runtime.GOOS == "windows"},
	} {
		path, folder := filepath.Join(root, filepath.FromSlash(c.path)), filepath.Join(root, c.folder)
		if got := InFolder(path, folder); got != c.want {
			t.Errorf("%s in %s: %v", path, folder, got)
		}
	}
}
