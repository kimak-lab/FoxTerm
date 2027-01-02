package bots

import (
	"errors"
	"fmt"
	"log"
	"slices"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/org"
	"foxterm/internal/domain/session"
	"foxterm/protocol/api"
)

var errNoFolder = errors.New("Choose the project on this computer first.")

func errElsewhere(c *chat) error {
	return fmt.Errorf("This chat is on another computer now: %s. Continue it here first.", c.Sharing.Computer)
}

// here returns the state of the code for a chat whose bot has missed something. The lock must not be held, because git can be
// slow.
func (s *Service) here(chatID string) bot.Work {
	s.mu.Lock()
	c := s.chats[chatID]
	if c == nil || c.Missed == 0 || c.ProjectID == "" || c.Folder == "" {
		s.mu.Unlock()
		return bot.Work{}
	}
	folder := c.Folder
	s.mu.Unlock()
	return s.cfg.Work(folder)
}

// movedLocked is what the bot has to know before it gets the items of these IDs.
func (s *Service) movedLocked(c *chat, ids []int, here bot.Work) string {
	var items []bot.Item
	for _, i := range c.items {
		if i.ID >= c.Missed && !slices.Contains(ids, i.ID) {
			items = append(items, i)
		}
	}
	return bot.Moved(bot.Move{From: c.Before, To: bot.Place{Computer: s.cfg.Computer, Work: here}, Folder: c.Folder, Project: c.ProjectID != ""}, items)
}

// answeredLocked is called when the program does something in a turn: it has taken what it was given.
func (s *Service) answeredLocked(c *chat) {
	if !c.caughtUp {
		return
	}
	c.caughtUp, c.Missed, c.Before = false, 0, bot.Place{}
	if err := s.writeLocked(); err != nil {
		log.Print(err)
	}
}

// lookLocked notes the state of the code at the end of a turn, for the other computers.
func (s *Service) lookLocked(c *chat) {
	if s.closed || s.cfg.Call == nil || c.ProjectID == "" {
		return
	}
	folder := c.Folder
	s.running.Go(func() {
		work := s.cfg.Work(folder)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.chats[c.ID] == c && !c.Sharing.Elsewhere && c.Work != work {
			c.Work = work
			s.keepOrLogLocked()
		}
	})
}

// Comparison is what the user should know before they go on with a chat here.
type Comparison struct {
	// Before is where the chat was, and Here this computer.
	Before bot.Place `json:"before"`
	Here   bot.Place `json:"here"`
	// Trusted means that bots may work in the folder already.
	Trusted bool `json:"trusted"`
	// Missing is why the AI CLI of the bot cannot be started here, or "".
	Missing string `json:"missing"`
}

// Compare looks at the code of a project for a chat of another computer. The project is "" if none is chosen.
func (s *Service) Compare(chatID, projectID string) (Comparison, error) {
	if err := s.open(); err != nil {
		return Comparison{}, err
	}
	p, ok := find(s.cfg.Projects(), projectID)
	if !ok && projectID != "" {
		return Comparison{}, errNoProject
	}
	s.mu.Lock()
	c := s.chats[chatID]
	if c == nil {
		s.mu.Unlock()
		return Comparison{}, errNoChat
	}
	out := Comparison{
		Before: bot.Place{Computer: c.Sharing.Computer, Work: c.Work}, Here: bot.Place{Computer: s.cfg.Computer},
		Trusted: !ok || session.SamePath(s.trusted[projectID], p.Path),
	}
	kind := s.botLocked(c.BotID).Kind
	s.mu.Unlock()
	if err := s.installed(kind); err != nil {
		out.Missing = err.Error()
	}
	if ok {
		out.Here.Work = s.cfg.Work(p.Path)
	}
	return out, nil
}

func (s *Service) installed(kind session.Kind) error {
	options := s.cfg.Options()
	program := options.Claude
	if kind == session.Codex {
		program = options.Codex
	}
	return s.cfg.Installed(program)
}

// Continued is what came of Continue.
type Continued string

const (
	ContinuedHere Continued = "here"
	// ContinueBusy means that the bot works on the other computer, and ContinueSilent that it did, but that the other computer
	// has not said anything for a while. Only then the user may go on anyway.
	ContinueBusy   Continued = "busy"
	ContinueSilent Continued = "silent"
)

// Continue makes this computer the one that holds a chat. The bot works in the folder of the project from now on, or in its own
// one. It does nothing before the user sends a message.
func (s *Service) Continue(chatID, projectID string, anyway bool) (Continued, error) {
	if err := s.open(); err != nil {
		return "", err
	}
	p, ok := find(s.cfg.Projects(), projectID)
	if !ok && projectID != "" {
		return "", errNoProject
	}
	s.exchanging.Lock()
	defer s.exchanging.Unlock()
	s.mu.Lock()
	c := s.chats[chatID]
	var err error
	switch {
	case c == nil:
		err = errNoChat
	case s.closed:
		err = errors.New("FoxTerm is closing.")
	case !c.Sharing.Elsewhere && c.Folder != "":
		s.mu.Unlock()
		return ContinuedHere, nil // it was pressed twice
	case c.Project != "" && projectID == "":
		err = errNoFolder
	}
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	kind, account, on, botID := s.botLocked(c.BotID).Kind, s.sync.Account, s.onLocked(), c.BotID
	s.mu.Unlock()
	if err := s.installed(kind); err != nil {
		return "", err
	}
	if on && s.cfg.Home(projectID) != "" && s.cfg.Home(projectID) != account && projectID != "" {
		return "", errors.New("This project belongs to an organization on another server. What was said in the chat must not get there, so choose another project.")
	}
	folder := p.Path
	if projectID == "" {
		if folder, err = s.cfg.Chats.Folder(botID); err != nil {
			return "", fmt.Errorf("Cannot make a folder for the bot: %w", err)
		}
	}
	if on {
		if state, err := s.take(c, account, anyway); err != nil || state != ContinuedHere {
			return state, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chats[chatID] != c {
		return "", errNoChat
	}
	if c.Sharing.Elsewhere {
		c.Before = bot.Place{Computer: c.Sharing.Computer, Work: c.Work}
	}
	before := c.Chat
	c.Sharing.Elsewhere, c.Sharing.Busy, c.Sharing.Computer, c.Sharing.SentBusy = false, false, "", false
	c.ProjectID, c.Folder, c.paused = projectID, folder, true
	if projectID != "" {
		if s.sync.Folders == nil {
			s.sync.Folders = map[string]string{}
		}
		if c.Project != "" {
			s.sync.Folders[c.Project] = projectID
		}
		c.Project = p.Name
	}
	if err := s.loadLocked(c); err != nil {
		c.Chat = before
		return "", err
	}
	s.settleLocked(c) // it may have been loaded while it was open on the other computer
	if err := s.keepLocked(); err != nil {
		c.Chat = before
		return "", err
	}
	s.cfg.OnChange()
	return ContinuedHere, nil
}

// take asks the server for a chat, and gets everything that was said in it until then.
func (s *Service) take(c *chat, account string, anyway bool) (Continued, error) {
	ctx := s.link.ctx
	err := s.call(ctx, account, "POST", org.Path(api.PathBotTake, c.ID), api.TakeBotChat{Anyway: anyway}, nil)
	switch code(err) {
	case api.CodeBusy:
		return ContinueBusy, nil
	case api.CodeSilent:
		return ContinueSilent, nil
	}
	unknown := code(err) == api.CodeNotFound
	if err != nil && !unknown {
		return "", fmt.Errorf("The server has to agree, so that the chat does not go on at two computers: %w", err)
	}
	if err := s.pull(ctx, account); err != nil && err != errAgain {
		return "", err
	}
	s.mu.Lock()
	there := s.chats[c.ID] == c
	s.mu.Unlock()
	switch {
	case !there:
		return "", errNoChat
	case unknown:
		// The server was restored, and the other computer has not told it about the chat since. This one does that next.
		return ContinuedHere, nil
	}
	if err := s.pullChat(ctx, account, c); err != nil {
		return "", err
	}
	return ContinuedHere, nil
}
