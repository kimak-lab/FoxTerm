package ui

import (
	"context"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/wiki"
	wikis "foxterm/internal/usecase/wiki"
	"foxterm/protocol/api"
)

// WikiService is the API for the wikis of organizations. What it returns was written by other people: show it as text.
type WikiService struct {
	lang func() locale.Lang
	wiki *wikis.Service
	emit func(event string, data ...any) bool
}

// WikiPlace is the data of the "wiki" event, after something that Look returns was changed.
type WikiPlace struct {
	Account string `json:"account"`
	Org     string `json:"org"`
}

// WikiProgress is the data of the "wiki-import" event.
type WikiProgress struct {
	ID   string `json:"id"`
	Done int    `json:"done"`
	All  int    `json:"all"`
}

// WikiChanged can be called before the window is open.
func (a *App) WikiChanged(account, org string) {
	if a.app != nil {
		a.app.Event.Emit("wiki", WikiPlace{account, org})
	}
}

// WikiAsks tells the user that an agent wants to change a page, or that this is over. The window does not come to the front, and
// opens nothing by itself: they could be typing.
func (a *App) WikiAsks(id string, waiting bool) {
	if a.app == nil {
		return
	}
	a.app.Event.Emit("wiki-questions")
	if a.notices == nil {
		return
	}
	id = "wiki-" + id
	if !waiting {
		a.notices.Withdraw(id)
		return
	}
	lang := a.prefs.lang()
	a.notices.queue(id, &message{id: id, sound: a.prefs.get().Notifications.Sound,
		title: locale.T(lang, "An agent wants to change the wiki"), body: locale.T(lang, "Open FoxTerm to look at the change and to decide.")})
}

// Questions returns the changes that agents have proposed, the oldest first.
func (s *WikiService) Questions() ([]wikis.Question, error) { return s.wiki.Questions() }

// Question returns one with the text of the page before and after.
func (s *WikiService) Question(id string) (wikis.Asked, error) { return s.wiki.Question(id) }

// Answer saves the change if the user agrees.
func (s *WikiService) Answer(ctx context.Context, id string, agree bool) error {
	return s.wiki.Answer(ctx, id, agree)
}

// Look returns the tree of a wiki, without the text of its pages. It does not ask the server.
func (s *WikiService) Look(account, org string) (wikis.View, error) { return s.wiki.Look(account, org) }

func (s *WikiService) Page(account, org, id string) (wikis.Open, error) {
	return s.wiki.Page(account, org, id)
}

func (s *WikiService) Search(account, org, query string) ([]wiki.Hit, error) {
	return s.wiki.Search(account, org, query)
}

func (s *WikiService) Add(ctx context.Context, account, org, parent, title string) (string, error) {
	return s.wiki.Add(ctx, account, org, parent, title)
}

// Save does not save anything if somebody else has saved the page meanwhile, see wikis.Saved.
func (s *WikiService) Save(ctx context.Context, account, org, id string, page api.SaveWikiPage) (wikis.Saved, error) {
	return s.wiki.Save(ctx, account, org, id, page)
}

func (s *WikiService) KeepDraft(account, org string, draft wiki.Draft) error {
	return s.wiki.KeepDraft(account, org, draft)
}

func (s *WikiService) DropDraft(account, org, id string) error {
	return s.wiki.DropDraft(account, org, id)
}

func (s *WikiService) Move(ctx context.Context, account, org, id string, to api.MoveWikiPage) error {
	return s.wiki.Move(ctx, account, org, id, to)
}

func (s *WikiService) Delete(ctx context.Context, account, org, id string) error {
	return s.wiki.Delete(ctx, account, org, id)
}

func (s *WikiService) Trash(ctx context.Context, account, org string) ([]api.WikiTrashed, error) {
	return s.wiki.Trash(ctx, account, org)
}

func (s *WikiService) Restore(ctx context.Context, account, org, id string) error {
	return s.wiki.Restore(ctx, account, org, id)
}

func (s *WikiService) Wipe(ctx context.Context, account, org, id string) error {
	return s.wiki.Wipe(ctx, account, org, id)
}

func (s *WikiService) Revisions(ctx context.Context, account, org, id string, before int64) ([]api.WikiRevision, error) {
	return s.wiki.Revisions(ctx, account, org, id, before)
}

func (s *WikiService) Revision(ctx context.Context, account, org, id string, number int64) (api.WikiRevision, error) {
	return s.wiki.Revision(ctx, account, org, id, number)
}

func (s *WikiService) WipeRevision(ctx context.Context, account, org, id string, number int64) error {
	return s.wiki.WipeRevision(ctx, account, org, id, number)
}

func (s *WikiService) pick(title string) (string, error) {
	home, _ := os.UserHomeDir()
	return application.Get().Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle(locale.T(langOf(s.lang), title)).
		SetDirectory(home).
		PromptForSingleSelection()
}

// Export asks where to, and writes a new folder called name there. Its Folder is empty if the user has cancelled. older is for
// what is only on this computer after the server was restored.
func (s *WikiService) Export(ctx context.Context, account, org, name string, older bool) (wikis.Exported, error) {
	in, err := s.pick("Export the wiki into a new folder in")
	if err != nil || in == "" {
		return wikis.Exported{}, err
	}
	return s.wiki.Export(ctx, account, org, name, in, older)
}

func (s *WikiService) DropOlder(account, org string) error { return s.wiki.DropOlder(account, org) }

// ChooseImport asks for a folder with Markdown files, and returns what would come from it. The ID is empty if the user has
// cancelled.
func (s *WikiService) ChooseImport(account, org, parent string) (wikis.Preview, error) {
	folder, err := s.pick("Choose a folder with Markdown files")
	if err != nil || folder == "" {
		return wikis.Preview{}, err
	}
	return s.wiki.LookAtFolder(account, org, parent, folder)
}

// Import adds the pages of a preview. After an error, calling it again goes on where it was.
func (s *WikiService) Import(ctx context.Context, id string) error {
	return s.wiki.Import(ctx, id, func(done, all int) { s.emit("wiki-import", WikiProgress{id, done, all}) })
}
