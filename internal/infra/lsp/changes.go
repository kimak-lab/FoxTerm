package lsp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/infra/files"
)

// A server keeps what it has read. Agents change files while it runs, and FoxTerm watches only what
// its panel shows. So before a question, the project is looked at, and the server is told what has
// changed, as an editor with a file watcher would. What Git ignores is not looked at.

const (
	// scanEvery is the shortest time between two looks. A slow one makes it longer.
	scanEvery  = 2 * time.Second
	maxChanges = 1000 // in one notification
)

// The change types of LSP.
const (
	created = 1
	changed = 2
	deleted = 3
)

type fileChange struct {
	URI  string `json:"uri"`
	Type int    `json:"type"`
}

type stamp struct {
	size    int64
	changed time.Time
}

type tracker struct {
	files map[string]stamp
	next  time.Time
}

func watched(language, name string) bool {
	switch base := path.Base(name); language {
	case lsp.Go:
		return strings.HasSuffix(base, ".go") || base == "go.mod" || base == "go.sum" || base == "go.work"
	default:
		l, _ := lsp.LanguageByID(language)
		_, ok := l.Extensions[strings.ToLower(path.Ext(base))]
		return ok || strings.HasSuffix(base, ".json")
	}
}

// scan returns what has changed in the project in dir since the last scan. The first one finds
// nothing. It is not safe to call from more than one goroutine.
func (t *tracker) scan(ctx context.Context, dir, language string) []fileChange {
	start := time.Now()
	if start.Before(t.next) {
		return nil
	}
	found, err := files.Find(ctx, dir)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	now := make(map[string]stamp, len(t.files))
	var out []fileChange
	note := func(name string, kind int) {
		out = append(out, fileChange{URI: fileURI(filepath.Join(dir, filepath.FromSlash(name))), Type: kind})
	}
	for _, name := range found.Files {
		if !watched(language, name) {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			continue
		}
		s := stamp{info.Size(), info.ModTime()}
		now[name] = s
		before, had := t.files[name]
		switch {
		case t.files == nil:
		case !had:
			note(name, created)
		case before.size != s.size || !before.changed.Equal(s.changed):
			note(name, changed)
		}
	}
	for name, s := range t.files {
		if _, ok := now[name]; ok {
			continue
		}
		// It can also be left out of a project that is too large to look at completely.
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name))); errors.Is(err, fs.ErrNotExist) {
			note(name, deleted)
		} else {
			now[name] = s
		}
	}
	t.files = now
	t.next = time.Now().Add(max(scanEvery, 10*time.Since(start)))
	slices.SortFunc(out, func(a, b fileChange) int { return strings.Compare(a.URI, b.URI) })
	return out
}
