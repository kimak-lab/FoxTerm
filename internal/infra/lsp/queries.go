package lsp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/infra/files"
)

// What the page can ask about a file of a project, and what of the answers it gets.

const (
	maxLocations   = 50
	maxOutside     = 10
	maxHover       = 16 << 10
	maxDiagnostics = 500
	maxText        = 2 << 10 // of the message of a diagnostic
	maxPosition    = 1 << 30
)

// How long an answer may take. The first load of a project by gopls can take half a minute.
const (
	answerWait = 90 * time.Second
	hoverWait  = 20 * time.Second
)

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type span struct {
	Start position `json:"start"`
	End   position `json:"end"`
}

func at(line, column int) position {
	clamp := func(n int) int { return min(max(n-1, 0), maxPosition) }
	return position{Line: clamp(line), Character: clamp(column)}
}

// counted turns a position of a server into one that is counted from 1.
func counted(p position) (line, column int) {
	clamp := func(n int) int { return min(max(n, 0), maxPosition) + 1 }
	return clamp(p.Line), clamp(p.Character)
}

// query sends a request about a file of a project. The file is read here, with the limits and checks of
// the file viewer, so that the page chooses only which one.
func (m *Manager) query(ctx context.Context, projectID, path string, wait time.Duration, method string, params map[string]any, result any) (*server, error) {
	l, languageID, ok := lsp.LanguageOf(path)
	if !ok {
		return nil, lsp.ErrUnsupported
	}
	s, err := m.acquire(projectID, l)
	if err != nil {
		return nil, err
	}
	defer m.release(s)
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	late := func(err error) error {
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("The language server did not answer in time. It may still be loading the project.")
		}
		return err
	}
	select {
	case <-s.ready:
	case <-ctx.Done():
		return nil, late(ctx.Err())
	}
	if s.startErr != nil {
		return nil, s.startErr
	}

	file, err := files.Read(s.folder, path, false)
	switch {
	case err != nil:
		return nil, err
	case file.Secret:
		return nil, errors.New("This file may contain secrets, so it is not given to the language server.")
	case file.Binary:
		return nil, errors.New("This file is binary.")
	case file.Truncated:
		return nil, errors.New("This file is too large for language support.")
	}
	uri := fileURI(filepath.Join(s.dir, filepath.FromSlash(cmp.Or(file.LinkedTo, path))))
	answer, err := s.ask(ctx, uri, languageID, file.Text, method, params)
	if err != nil {
		return nil, err
	}
	return s, late(answer(ctx, result))
}

// within returns the path of a file of the project of s that a server has named, if it is one that the
// file viewer opens.
func within(s *server, path string) (string, bool) {
	for _, dir := range []string{s.dir, s.folder} {
		rel, err := filepath.Rel(dir, path)
		if err == nil && filepath.IsLocal(rel) && files.IsFile(s.folder, filepath.ToSlash(rel)) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

// Definition returns where what is at a place in a file is defined.
func (m *Manager) Definition(ctx context.Context, projectID, path string, line, column int) (lsp.Definition, error) {
	var result json.RawMessage
	s, err := m.query(ctx, projectID, path, answerWait, "textDocument/definition",
		map[string]any{"position": at(line, column)}, &result)
	out := lsp.Definition{Locations: []lsp.Location{}, Outside: []string{}}
	if err != nil {
		return out, err
	}
	// A location, a list of them, or nothing.
	type location struct {
		URI    string `json:"uri"`
		Range  span   `json:"range"`
		Target string `json:"targetUri"`
		Select span   `json:"targetSelectionRange"`
	}
	var list []location
	if json.Unmarshal(result, &list) != nil {
		var one location
		if json.Unmarshal(result, &one) != nil {
			return out, errMessage
		}
		list = []location{one}
	}
	for _, l := range list[:min(len(list), maxLocations)] {
		if l.Target != "" {
			l.URI, l.Range = l.Target, l.Select
		}
		file, ok := pathOfURI(l.URI)
		if !ok {
			continue
		}
		if rel, ok := within(s, file); ok {
			line, column := counted(l.Range.Start)
			out.Locations = append(out.Locations, lsp.Location{Path: rel, Line: line, Column: column})
		} else if name := shorten(file, 1024); len(out.Outside) < maxOutside && !slices.Contains(out.Outside, name) {
			out.Outside = append(out.Outside, name)
		}
	}
	return out, nil
}

// Hover returns what the server says about a place in a file. It is plain text, never markup: it can
// hold anything that is written in a comment.
func (m *Manager) Hover(ctx context.Context, projectID, path string, line, column int) (string, error) {
	var result struct {
		Contents json.RawMessage `json:"contents"`
	}
	s, err := m.query(ctx, projectID, path, hoverWait, "textDocument/hover",
		map[string]any{"position": at(line, column)}, &result)
	if err != nil {
		return "", err
	}
	text := hoverText(result.Contents, 0)
	if s.key.language == lsp.TypeScript {
		text = unfenced(text)
	}
	return shorten(strings.TrimSpace(text), maxHover), nil
}

// unfenced leaves out the lines that Markdown puts around code.
func unfenced(text string) string {
	lines := strings.Split(text, "\n")
	return strings.Join(slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, "```") }), "\n")
}

// hoverText takes the text out of the forms of the contents of a hover: a string, one with a kind or
// language, or a list of those.
func hoverText(contents json.RawMessage, depth int) string {
	var text string
	if json.Unmarshal(contents, &text) == nil {
		return text
	}
	var marked struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(contents, &marked) == nil {
		return marked.Value
	}
	var list []json.RawMessage
	if depth > 0 || json.Unmarshal(contents, &list) != nil {
		return ""
	}
	var parts []string
	for size, i := 0, 0; i < len(list) && size < maxHover; i++ {
		if part := hoverText(list[i], depth+1); part != "" {
			parts = append(parts, part)
			size += len(part)
		}
	}
	return strings.Join(parts, "\n\n")
}

// Diagnostics returns the errors and warnings of a file.
func (m *Manager) Diagnostics(ctx context.Context, projectID, path string) ([]lsp.Diagnostic, error) {
	var result struct {
		Items []struct {
			Range    span   `json:"range"`
			Severity int    `json:"severity"`
			Message  string `json:"message"`
			Source   string `json:"source"`
		} `json:"items"`
	}
	out := []lsp.Diagnostic{}
	_, err := m.query(ctx, projectID, path, answerWait, "textDocument/diagnostic", map[string]any{}, &result)
	if err != nil {
		return out, err
	}
	for _, item := range result.Items[:min(len(result.Items), maxDiagnostics)] {
		d := lsp.Diagnostic{Severity: "error", Message: shorten(item.Message, maxText), Source: shorten(item.Source, 100)}
		switch item.Severity {
		case 2:
			d.Severity = "warning"
		case 3:
			d.Severity = "info"
		case 4:
			d.Severity = "hint"
		}
		d.Line, d.Column = counted(item.Range.Start)
		d.EndLine, d.EndColumn = counted(item.Range.End)
		out = append(out, d)
	}
	return out, nil
}
