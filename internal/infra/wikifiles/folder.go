package wikifiles

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

// maxEntries is how much of a folder is looked at. Somebody could choose the whole disk.
const maxEntries = 200_000

var errTooMany = errors.New("This folder has too many files. Choose one that only has the pages.")

// Folders implements wiki.Folders.
type Folders struct{}

func (Folders) Read(folder string) (files []wiki.File, others int, err error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	entries, pages := 0, 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entries++; entries > maxEntries {
			return errTooMany
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			others++
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(path.Ext(name))
		if ext != ".md" && ext != ".markdown" && name != wiki.Manifest {
			others++
			return nil
		}
		f := wiki.File{Path: name}
		most := int64(api.MaxWikiBody + 3) // with a byte order mark
		if name == wiki.Manifest {
			most = 16 << 20
		}
		info, err := d.Info()
		switch pages++; {
		case err != nil:
			return err
		case d.Type()&fs.ModeSymlink != 0:
			f.Problem = wiki.IsLink
		case !d.Type().IsRegular():
			f.Problem = wiki.NoText
		case info.Size() > most:
			// Ends of lines with two characters become one.
			f.Problem = wiki.TooLarge
		case pages > api.MaxWikiPages+1:
			f.Problem = wiki.TooMany
		default:
			body, err := root.ReadFile(filepath.FromSlash(name))
			if err != nil {
				return err
			}
			f.Body = string(body)
		}
		files = append(files, f)
		return nil
	})
	return files, others, err
}

func (Folders) Write(in, name string, files []wiki.File) (string, error) {
	name = wiki.FileName(name)
	to := filepath.Join(in, name)
	for n := 2; ; n++ {
		err := os.Mkdir(to, 0o755)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || n > 1000 {
			return "", err
		}
		to = filepath.Join(in, fmt.Sprintf("%s (%d)", name, n))
	}
	root, err := os.OpenRoot(to)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for _, f := range files {
		file := filepath.FromSlash(f.Path)
		if err := root.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return to, err
		}
		w, err := root.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return to, err
		}
		_, err = w.WriteString(f.Body)
		if err := errors.Join(err, w.Close()); err != nil {
			return to, err
		}
	}
	return to, nil
}
