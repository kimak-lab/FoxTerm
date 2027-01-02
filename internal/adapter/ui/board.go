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
	boards *boards.Service // nil as long as they do not show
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

var errNoBoards = errors.New("Boards are not ready yet.")

// Shown reports whether there is anything to show. Without that, all others return an error.
func (s *BoardService) Shown() bool { return s.boards != nil }

func (s *BoardService) get() (*boards.Service, error) {
	if s.boards == nil {
		return nil, errNoBoards
	}
	return s.boards, nil
}

// Look returns a board without the text of its issues. It does not ask the server.
func (s *BoardService) Look(account, org, id string) (boards.View, error) {
	b, err := s.get()
	if err != nil {
		return boards.View{}, err
	}
	return b.Look(account, org, id)
}

func (s *BoardService) Search(account, org, id, query string) ([]board.Card, error) {
	b, err := s.get()
	if err != nil {
		return nil, err
	}
	return b.Search(account, org, id, query)
}

func (s *BoardService) Open(account, org, issue string) (boards.Open, error) {
	b, err := s.get()
	if err != nil {
		return boards.Open{}, err
	}
	return b.Open(account, org, issue)
}

// Add makes a board. The IDs of the board and its columns are chosen here.
func (s *BoardService) Add(ctx context.Context, account, org string, n api.NewBoard) (string, error) {
	b, err := s.get()
	if err != nil {
		return "", err
	}
	return b.AddBoard(ctx, account, org, n)
}

// Save changes the settings of a board. A new column or label has no ID.
func (s *BoardService) Save(ctx context.Context, account, org, id string, n api.SaveBoard) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.SaveBoard(ctx, account, org, id, n)
}

func (s *BoardService) Delete(ctx context.Context, account, org, id string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.DeleteBoard(ctx, account, org, id)
}

func (s *BoardService) AddLabel(ctx context.Context, account, org, id, name, color string) (string, error) {
	b, err := s.get()
	if err != nil {
		return "", err
	}
	return b.AddLabel(ctx, account, org, id, name, color)
}

func (s *BoardService) AddIssue(ctx context.Context, account, org, id string, n api.NewIssue) (string, error) {
	b, err := s.get()
	if err != nil {
		return "", err
	}
	return b.AddIssue(ctx, account, org, id, n)
}

// Change changes everything of an issue but its text.
func (s *BoardService) Change(ctx context.Context, account, org, issue string, parts []api.IssuePart, add, remove []string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.Change(ctx, account, org, issue, parts, add, remove)
}

// SaveText does not save anything if somebody else has saved the text meanwhile, see boards.Saved.
func (s *BoardService) SaveText(ctx context.Context, account, org, issue, tag string, text api.IssueText) (boards.Saved, error) {
	b, err := s.get()
	if err != nil {
		return boards.Saved{}, err
	}
	return b.SaveText(ctx, account, org, issue, tag, text)
}

func (s *BoardService) Move(ctx context.Context, account, org, id string, to api.MoveIssues) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.Move(ctx, account, org, id, to)
}

func (s *BoardService) DeleteIssue(ctx context.Context, account, org, issue string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.Delete(ctx, account, org, issue)
}

func (s *BoardService) Trash(ctx context.Context, account, org string) ([]api.IssueTrashed, error) {
	b, err := s.get()
	if err != nil {
		return nil, err
	}
	return b.Trash(ctx, account, org)
}

func (s *BoardService) Restore(ctx context.Context, account, org, issue string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.Restore(ctx, account, org, issue)
}

func (s *BoardService) Wipe(ctx context.Context, account, org, issue string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.Wipe(ctx, account, org, issue)
}

func (s *BoardService) Events(ctx context.Context, account, org, issue string, before int64) ([]api.IssueEvent, error) {
	b, err := s.get()
	if err != nil {
		return nil, err
	}
	return b.Events(ctx, account, org, issue, before)
}

func (s *BoardService) Event(ctx context.Context, account, org, issue string, number int64) (api.IssueEvent, error) {
	b, err := s.get()
	if err != nil {
		return api.IssueEvent{}, err
	}
	return b.Event(ctx, account, org, issue, number)
}

func (s *BoardService) AddComment(ctx context.Context, account, org, issue, body string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.AddComment(ctx, account, org, issue, body)
}

func (s *BoardService) SaveComment(ctx context.Context, account, org, comment, body string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.SaveComment(ctx, account, org, comment, body)
}

func (s *BoardService) DeleteComment(ctx context.Context, account, org, comment string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.DeleteComment(ctx, account, org, comment)
}

func (s *BoardService) KeepDraft(account, org string, draft board.Draft) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.KeepDraft(account, org, draft)
}

func (s *BoardService) DropDraft(account, org, kind, on string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.DropDraft(account, org, kind, on)
}

// Image returns an image as an address for the page.
func (s *BoardService) Image(ctx context.Context, account, org, id string) (string, error) {
	b, err := s.get()
	if err != nil {
		return "", err
	}
	return b.Image(ctx, account, org, id)
}

func (s *BoardService) WipeImage(ctx context.Context, account, org, id string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.WipeImage(ctx, account, org, id)
}

// AddImage makes an image ready that the page has.
func (s *BoardService) AddImage(account, org, name string, data []byte) (BoardImage, error) {
	b, err := s.get()
	if err != nil {
		return BoardImage{}, err
	}
	id, err := b.Prepare(account, org, data)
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
	b, err := s.get()
	if err != nil {
		return boards.Exported{}, err
	}
	in, err := s.ask().CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).SetTitle(locale.T(langOf(s.lang), "Export the board into a new folder in")).PromptForSingleSelection()
	if err != nil || in == "" {
		return boards.Exported{}, err
	}
	return b.Export(ctx, account, org, id, in, older, func(done, all int) { s.emit("board-export", BoardProgress{done, all}) })
}

func (s *BoardService) DropOlder(account, org string) error {
	b, err := s.get()
	if err != nil {
		return err
	}
	return b.DropOlder(account, org)
}
