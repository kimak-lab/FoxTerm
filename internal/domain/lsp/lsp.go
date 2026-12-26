// Package lsp is what the file viewer shows of a language server: definitions, hover texts, and errors. Lines and
// columns are counted from 1, and columns in UTF-16 code units, as in the viewer.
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

// LanguageServer is a language with support, and its server.
type LanguageServer struct {
	ID string
	// Name is what the user is told runs.
	Name string
	// Extensions has the LSP language ID of each file extension that the server is asked about.
	Extensions map[string]string
}

// Languages are all of them.
var Languages = []LanguageServer{
	{Go, "gopls", map[string]string{".go": "go"}},
	{TypeScript, "TypeScript", map[string]string{
		".ts": "typescript", ".mts": "typescript", ".cts": "typescript", ".tsx": "typescriptreact",
		".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".jsx": "javascriptreact",
	}},
}

// LanguageByID returns one of Languages.
func LanguageByID(id string) (LanguageServer, bool) {
	i := slices.IndexFunc(Languages, func(l LanguageServer) bool { return l.ID == id })
	if i < 0 {
		return LanguageServer{}, false
	}
	return Languages[i], true
}

// LanguageOf returns the language of a file by its name, and its LSP language ID.
func LanguageOf(name string) (LanguageServer, string, bool) {
	ext := strings.ToLower(path.Ext(name))
	for _, l := range Languages {
		if id, ok := l.Extensions[ext]; ok {
			return l, id, true
		}
	}
	return LanguageServer{}, "", false
}

var (
	ErrNotAllowed  = errors.New("Language support is not turned on for this project.")
	ErrNoProject   = errors.New("There is no such project on this computer.")
	ErrUnsupported = errors.New("There is no language support for this kind of file.")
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
