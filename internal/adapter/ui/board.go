package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/domain/board"
	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/picture"
	"foxterm/internal/domain/screen"
	boards "foxterm/internal/usecase/board"
	"foxterm/protocol/api"
)

// BoardService is the API for the boards of organizations. It is only for the window. What it returns was written by other
// people: show it as text.
type BoardService struct {
	lang   func() locale.Lang
	boards *boards.Service
	emit   func(event string, data ...any) bool
	clip   client.LocalClipboard // nil where the page gets images by itself
}

// BoardPlace is the data of the "board" event, after something that Look or Open returns was changed.
type BoardPlace struct {
	Account string `json:"account"`
	Org     string `json:"org"`
}

// BoardProgress is the data of the "board-export" event.
type BoardProgress struct {
	Done int `json:"done"`
	All  int `json:"all"`
}

// BoardImage is one that is ready, for ![Name](image:ID).
type BoardImage struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// BoardChanged can be called before the window is open.
func (a *App) BoardChanged(account, org string) {
	if a.app != nil {
		a.app.Event.Emit("board", BoardPlace{account, org})
	}
}

// Look returns a board without the text of its issues. It does not ask the server.
func (s *BoardService) Look(account, org, id string) (boards.View, error) {
	return s.boards.Look(account, org, id)
}

func (s *BoardService) Search(account, org, id, query string) ([]board.Card, error) {
	return s.boards.Search(account, org, id, query)
}

func (s *BoardService) Open(account, org, issue string) (boards.Open, error) {
	return s.boards.Open(account, org, issue)
}

// Add makes a board. The IDs of the board and its columns are chosen here.
func (s *BoardService) Add(ctx context.Context, account, org string, n api.NewBoard) (string, error) {
	return s.boards.AddBoard(ctx, account, org, n)
}

// Save changes the settings of a board. A new column or label has no ID.
func (s *BoardService) Save(ctx context.Context, account, org, id string, n api.SaveBoard) error {
	return s.boards.SaveBoard(ctx, account, org, id, n)
}

func (s *BoardService) Delete(ctx context.Context, account, org, id string) error {
	return s.boards.DeleteBoard(ctx, account, org, id)
}

func (s *BoardService) AddLabel(ctx context.Context, account, org, id, name, color string) (string, error) {
	return s.boards.AddLabel(ctx, account, org, id, name, color)
}

func (s *BoardService) AddIssue(ctx context.Context, account, org, id string, n api.NewIssue) (string, error) {
	return s.boards.AddIssue(ctx, account, org, id, n)
}

// Change changes everything of an issue but its text.
func (s *BoardService) Change(ctx context.Context, account, org, issue string, parts []api.IssuePart, add, remove []string) error {
	return s.boards.Change(ctx, account, org, issue, parts, add, remove)
}

// SaveText does not save anything if somebody else has saved the text meanwhile, see boards.Saved.
func (s *BoardService) SaveText(ctx context.Context, account, org, issue, tag string, text api.IssueText) (boards.Saved, error) {
	return s.boards.SaveText(ctx, account, org, issue, tag, text)
}

func (s *BoardService) Move(ctx context.Context, account, org, id string, to api.MoveIssues) error {
	return s.boards.Move(ctx, account, org, id, to)
}

func (s *BoardService) DeleteIssue(ctx context.Context, account, org, issue string) error {
	return s.boards.Delete(ctx, account, org, issue)
}

func (s *BoardService) Trash(ctx context.Context, account, org string) ([]api.IssueTrashed, error) {
	return s.boards.Trash(ctx, account, org)
}

func (s *BoardService) Restore(ctx context.Context, account, org, issue string) error {
	return s.boards.Restore(ctx, account, org, issue)
}

func (s *BoardService) Wipe(ctx context.Context, account, org, issue string) error {
	return s.boards.Wipe(ctx, account, org, issue)
}

func (s *BoardService) Events(ctx context.Context, account, org, issue string, before int64) ([]api.IssueEvent, error) {
	return s.boards.Events(ctx, account, org, issue, before)
}

func (s *BoardService) Event(ctx context.Context, account, org, issue string, number int64) (api.IssueEvent, error) {
	return s.boards.Event(ctx, account, org, issue, number)
}

func (s *BoardService) AddComment(ctx context.Context, account, org, issue, body string) error {
	return s.boards.AddComment(ctx, account, org, issue, body)
}

func (s *BoardService) SaveComment(ctx context.Context, account, org, comment, body string) error {
	return s.boards.SaveComment(ctx, account, org, comment, body)
}

func (s *BoardService) DeleteComment(ctx context.Context, account, org, comment string) error {
	return s.boards.DeleteComment(ctx, account, org, comment)
}

func (s *BoardService) KeepDraft(account, org string, draft board.Draft) error {
	return s.boards.KeepDraft(account, org, draft)
}

func (s *BoardService) DropDraft(account, org, kind, on string) error {
	return s.boards.DropDraft(account, org, kind, on)
}

// Image returns an image as an address for the page.
func (s *BoardService) Image(ctx context.Context, account, org, id string) (string, error) {
	return s.boards.Image(ctx, account, org, id)
}

func (s *BoardService) WipeImage(ctx context.Context, account, org, id string) error {
	return s.boards.WipeImage(ctx, account, org, id)
}

// AddImage makes an image ready that the page has.
func (s *BoardService) AddImage(account, org, name string, data []byte) (BoardImage, error) {
	id, err := s.boards.Prepare(account, org, data)
	return BoardImage{id, name}, err
}

// PasteImage is for a webview that does not give the page the image in the clipboard. The ID is empty if there is none.
func (s *BoardService) PasteImage(ctx context.Context, account, org string) (BoardImage, error) {
	if s.clip == nil {
		return BoardImage{}, nil
	}
	data, err := s.clip.Read(ctx, screen.ClipImage)
	if errors.Is(err, screen.ErrClipGone) {
		return BoardImage{}, nil
	} else if err != nil {
		return BoardImage{}, err
	}
	return s.AddImage(account, org, "image", data)
}

func (s *BoardService) ask() *application.OpenFileDialogStruct {
	home, _ := os.UserHomeDir()
	return application.Get().Dialog.OpenFile().SetDirectory(home)
}

// ChooseImage asks for a file. The ID is empty if the user has cancelled.
func (s *BoardService) ChooseImage(account, org string) (BoardImage, error) {
	file, err := s.ask().CanChooseFiles(true).SetTitle(locale.T(langOf(s.lang), "Choose an image")).AddFilter("PNG, JPEG", "*.png;*.jpg;*.jpeg;*.PNG;*.JPG;*.JPEG").PromptForSingleSelection()
	if err != nil || file == "" {
		return BoardImage{}, err
	}
	name, data, err := readImage(file)
	if err != nil {
		return BoardImage{}, err
	}
	return s.AddImage(account, org, name, data)
}

// readImage does not read a file that is too large, or none, such as a pipe.
func readImage(file string) (name string, data []byte, err error) {
	f, err := os.Open(file)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, picture.ErrKind
	}
	data, err = io.ReadAll(io.LimitReader(f, picture.MaxSource+1)) // Prepare says if it is too large
	name = strings.NewReplacer("[", "(", "]", ")").Replace(filepath.Base(file))
	return name, data, err
}

// Export asks where to, and writes a new folder there. Its Folder is empty if the user has cancelled. older is for what is only
// on this computer after the server was restored.
func (s *BoardService) Export(ctx context.Context, account, org, id string, older bool) (boards.Exported, error) {
	in, err := s.ask().CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).SetTitle(locale.T(langOf(s.lang), "Export the board into a new folder in")).PromptForSingleSelection()
	if err != nil || in == "" {
		return boards.Exported{}, err
	}
	return s.boards.Export(ctx, account, org, id, in, older, func(done, all int) { s.emit("board-export", BoardProgress{done, all}) })
}

func (s *BoardService) DropOlder(account, org string) error {
	return s.boards.DropOlder(account, org)
}
