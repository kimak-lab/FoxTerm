// Package editor says how the editors of the user are asked to open a project, also one on another computer. Only
// the user may open an editor, in the app window: it runs a program.
package editor

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ID is an editor that FoxTerm knows.
type ID string

const (
	VSCode ID = "vscode"
	Cursor ID = "cursor"
	Zed    ID = "zed"
)

// All are the editors, in the order in which they are listed.
var All = []ID{VSCode, Cursor, Zed}

// Known reports whether FoxTerm knows the editor.
func (id ID) Known() bool { return slices.Contains(All, id) }

// Name is what the user calls the editor.
func (id ID) Name() string {
	switch id {
	case VSCode:
		return "VS Code"
	case Cursor:
		return "Cursor"
	case Zed:
		return "Zed"
	}
	return string(id)
}

// Editor is an editor on this computer.
type Editor struct {
	ID   ID     `json:"id"`
	Name string `json:"name"`
	// Path is the program to run. It is empty if there is none.
	Path string `json:"path"`
	// RemoteNote is what the user should know before it opens a project of another computer, or "".
	RemoteNote string `json:"remoteNote"`
}

// ErrNone means that the editor is not on this computer.
var ErrNone = errors.New("This editor was not found on this computer. Choose its program in Settings > General.")

// Target is what to open.
type Target struct {
	// Address is the one that ssh reaches the other computer at, or nil for this computer.
	Address *Address
	// Folder is the whole path of a folder, and File that of a file in it, or "". On another computer, both are
	// what RemotePath returns.
	Folder string
	File   string
	// Line and Column are where to go in the file, counted from 1. 0 stands for the first one.
	Line, Column int
}

// Arguments returns what the editor is started with to open the target in a new window.
func Arguments(id ID, t Target) ([]string, error) {
	// It would be taken for an option.
	if t.Folder == "" || strings.HasPrefix(t.Folder, "-") || strings.HasPrefix(t.File, "-") {
		return nil, errPath
	}
	place := fmt.Sprintf(":%d:%d", max(t.Line, 1), max(t.Column, 1))
	args := []string{"-n"}
	switch id {
	case VSCode, Cursor:
		// These take every number between colons for a line or a column, so a file such as "a:12" can only be
		// opened without one.
		goesTo := t.File != "" && !strings.Contains(withoutDrive(t.File), ":")
		file := t.File
		if goesTo {
			args = append(args, "--goto")
			file += place
		}
		if t.Address == nil {
			args = append(args, t.Folder)
			if file != "" {
				args = append(args, file)
			}
			return args, nil
		}
		on := "vscode-remote://ssh-remote+" + t.Address.String()
		args = append(args, "--folder-uri", on+escape(t.Folder))
		if file != "" {
			args = append(args, "--file-uri", on+escape(file))
		}
		return args, nil
	case Zed:
		paths := []string{t.Folder}
		if t.File != "" {
			// Only the last two numbers count here.
			paths = append(paths, t.File+place)
		}
		for i, path := range paths {
			if t.Address != nil {
				paths[i] = "ssh://" + t.Address.String() + escape(path)
			}
		}
		return append(args, paths...), nil
	}
	return nil, fmt.Errorf("FoxTerm does not know this editor: %s", id)
}
