package main

import (
	"context"
	"path/filepath"

	"foxterm/internal/lsp"
	"foxterm/internal/session"
)

// LanguageService is the API of the UI for language support: definitions, hover texts, and errors from
// a language server, for projects of this computer. A server can run code of its project, so it is only
// for the window: nothing that agents or other computers reach may call it, above all not Allow.
//
// Lines and columns are counted from 1, and columns in UTF-16 code units. Paths of files are as for
// reading a file. An event "language-changed" with a LanguageChange tells when to ask Status again.
//
// Asking for a definition, hover, or diagnostics starts the server. So the UI asks for diagnostics
// only when it shows a file, when that file changes on disk, and on an event that says so: asking on
// every event would start a server again that was stopped because it was not used.
type LanguageService struct {
	servers *lsp.Manager
}

// LanguageChange is the data of the "language-changed" event.
type LanguageChange struct {
	ProjectID string `json:"projectId"`
	// Diagnostics means that the errors of the file that is shown have to be asked again.
	Diagnostics bool `json:"diagnostics"`
}

// newLanguageService is for the instance whose data folder is data. env is the environment of the app,
// which the language servers get.
func newLanguageService(data string, env []string, projects func() []session.Project, changed func(LanguageChange)) *LanguageService {
	return &LanguageService{servers: lsp.NewManager(lsp.Config{
		Folder: filepath.Join(data, "language"), Env: env, Projects: projects,
		OnChange: func(id string, diagnostics bool) { changed(LanguageChange{ProjectID: id, Diagnostics: diagnostics}) },
	})}
}

// Status tells what could run for a project, what the user has allowed, and what runs. It starts
// nothing.
func (s *LanguageService) Status(projectID string) (lsp.Status, error) {
	return s.servers.Status(projectID)
}

// Allow sets which language servers may run for a project. Only the user may ask for it, in a dialog
// that shows the folder and the paths of the programs, which are passed back as Status gave them: if
// one has changed since, nothing is allowed. It replaces what was allowed before.
func (s *LanguageService) Allow(projectID, folder string, programs []lsp.Program) error {
	return s.servers.Allow(projectID, folder, programs)
}

// TurnOff takes the permission of a project back, and stops its servers.
func (s *LanguageService) TurnOff(projectID string) error { return s.servers.TurnOff(projectID) }

// Stop stops the servers of a project, or all of them for "". The UI calls it when the files panel is
// closed. What the user has allowed stays, and a server that failed can start again.
func (s *LanguageService) Stop(projectID string) { s.servers.Stop(projectID) }

// Definition returns where what is at a place in a file is defined. It starts the server, which can
// take half a minute, and the UI can cancel the call.
func (s *LanguageService) Definition(ctx context.Context, projectID, path string, line, column int) (lsp.Definition, error) {
	got, err := s.servers.Definition(ctx, projectID, path, line, column)
	return got, unlessCancelled(ctx, err)
}

// Hover returns what there is to say about a place in a file, as plain text, or "". The text is from
// the files of the project, so the UI must show it as text, never as HTML or Markdown.
func (s *LanguageService) Hover(ctx context.Context, projectID, path string, line, column int) (string, error) {
	got, err := s.servers.Hover(ctx, projectID, path, line, column)
	return got, unlessCancelled(ctx, err)
}

// Diagnostics returns the errors and warnings of a file, as it is on disk. Their messages are text.
func (s *LanguageService) Diagnostics(ctx context.Context, projectID, path string) ([]lsp.Diagnostic, error) {
	got, err := s.servers.Diagnostics(ctx, projectID, path)
	return got, unlessCancelled(ctx, err)
}

// close stops all servers, when the app ends.
func (s *LanguageService) close() { s.servers.Close() }

// enforce takes permissions back from projects that have another folder now, or are gone. The app
// calls it when the projects may have changed.
func (s *LanguageService) enforce() { s.servers.Enforce() }
