package boardfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"foxterm/internal/domain/board"
)

// Folders implements board.Folders.
type Folders struct{}

type folder struct {
	path string
	root *os.Root
}

func (Folders) Make(in, name string) (board.Folder, error) {
	to := filepath.Join(in, name)
	for n := 2; ; n++ {
		err := os.Mkdir(to, 0o755)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || n > 1000 {
			return nil, err
		}
		to = filepath.Join(in, fmt.Sprintf("%s (%d)", name, n))
	}
	root, err := os.OpenRoot(to)
	if err != nil {
		return nil, err
	}
	return &folder{to, root}, nil
}

func (f *folder) Path() string { return f.path }

func (f *folder) Write(name string, body []byte) error {
	file := filepath.FromSlash(name)
	if err := f.root.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	w, err := f.root.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = w.Write(body)
	return errors.Join(err, w.Close())
}

func (f *folder) Close() error { return f.root.Close() }
