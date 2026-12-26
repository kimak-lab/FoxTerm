// Package lsp gives the file viewer the definitions, hover texts, and errors of a language server.
//
// A language server can run code of the project that it reads. So none runs for a project until the
// user has turned support on for it, in the app window, for the programs that FoxTerm showed (see
// grants.go). Agents, hooks, and other computers must not use this package.
//
// Go alone speaks the protocol: it builds every setting, sends only the few messages that reading
// needs, never workspace/executeCommand, and takes from the answers only places, plain text, and
// errors. A server is never taken from inside a project, and never downloaded.
//
// Lines and columns are counted from 1, and columns in UTF-16 code units, as in the viewer.
//
// Nothing here is logged.
package lsp

import (
	"errors"
	"path"
	"slices"
	"strings"
)

// The languages with support. TypeScript includes JavaScript.
const (
	Go         = "go"
	TypeScript = "typescript"
)

type language struct {
	id string
	// server is what the user is told runs.
	server string
	// extensions has the LSP language ID of each file extension that the server is asked about.
	extensions map[string]string
}

var languages = []language{
	{Go, "gopls", map[string]string{".go": "go"}},
	{TypeScript, "TypeScript", map[string]string{
		".ts": "typescript", ".mts": "typescript", ".cts": "typescript", ".tsx": "typescriptreact",
		".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".jsx": "javascriptreact",
	}},
}

func languageByID(id string) (language, bool) {
	i := slices.IndexFunc(languages, func(l language) bool { return l.id == id })
	if i < 0 {
		return language{}, false
	}
	return languages[i], true
}

// languageOf returns the language of a file by its name, and its LSP language ID.
func languageOf(name string) (language, string, bool) {
	ext := strings.ToLower(path.Ext(name))
	for _, l := range languages {
		if id, ok := l.extensions[ext]; ok {
			return l, id, true
		}
	}
	return language{}, "", false
}

var (
	ErrNotAllowed  = errors.New("Language support is not turned on for this project.")
	ErrNoProject   = errors.New("There is no such project on this computer.")
	ErrUnsupported = errors.New("There is no language support for this kind of file.")
	errClosed      = errors.New("FoxTerm is closing.")
	errStopped     = errors.New("The language server has stopped.")
)

// Program is what runs for one language. The user allows exactly these paths.
type Program struct {
	Language string `json:"language"`
	// Path is the language server.
	Path string `json:"path"`
	// GoPath is the go command that gopls runs. It is empty for other servers.
	GoPath string `json:"goPath"`
}

// State of the server of one language in one project.
type State string

const (
	// Off means that the user has not allowed it.
	Off      State = "off"
	Stopped  State = "stopped"
	Starting State = "starting"
	Running  State = "running"
	// Failed means that it did not start, or ended by itself. Server.Error says why.
	Failed State = "failed"
)

// Server is what there is to know about the server of one language.
type Server struct {
	Language string `json:"language"`
	Name     string `json:"name"`
	// Extensions are the file name endings that the server is asked about, such as ".go".
	Extensions []string `json:"extensions"`
	// Program is what would run. Its path is empty if there is a Problem.
	Program Program `json:"program"`
	// Problem says why there is no program to run.
	Problem string `json:"problem"`
	// Allowed means that the user has allowed this program for the folder that the project is in.
	Allowed bool  `json:"allowed"`
	State   State `json:"state"`
	// Error says why the State is Failed.
	Error string `json:"error"`
}

// Status is the language support of one project.
type Status struct {
	// Folder is the folder of the project, which Allow takes.
	Folder string `json:"folder"`
	// Warning says why nothing is allowed, although the user may have allowed something before.
	Warning string   `json:"warning"`
	Servers []Server `json:"servers"`
}

// Location is a place in a file of the project.
type Location struct {
	// Path is relative to the project folder and separated by "/", as for reading a file.
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// Definition is where something is defined.
type Definition struct {
	Locations []Location `json:"locations"`
	// Outside are the files that are not opened, because they are not files of the project, such as
	// those of the standard library. They are only text to show.
	Outside []string `json:"outside"`
}

// Diagnostic is one error or warning of a file.
type Diagnostic struct {
	Line      int `json:"line"`
	Column    int `json:"column"`
	EndLine   int `json:"endLine"`
	EndColumn int `json:"endColumn"`
	// Severity is "error", "warning", "info", or "hint".
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Source   string `json:"source"`
}
