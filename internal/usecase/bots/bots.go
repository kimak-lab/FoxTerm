// Package bots lets the user chat with bots: it starts their AI CLIs, keeps what was said, and asks the user for permissions.
//
// A bot works with all rights of the user, and only they may decide what it does. So nothing that agents or other computers
// reach may use this package, but for bot.Agents, see messages.go.
package bots

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/store"
	"foxterm/protocol/api"
)

const (
	// idleTime is how long the program of a chat waits for the next message. A chat continues without it.
	idleTime = 10 * time.Minute
	// stopTime is how long a program gets to end a turn.
	stopTime = 5 * time.Second
	// saveTime is how long what was said can be lost if FoxTerm crashes.
	saveTime = 2 * time.Second
	// closeTime is how long Close waits for the programs.
	closeTime = 3 * time.Second
	// pollTime is how often a message of an agent is tried again while FoxTerm is locked.
	pollTime = time.Second
)

type Config struct {
	// File has the bots and the list of their chats, and Chats what was said in those.
	File   store.File
	Chats  bot.Chats
	Runner bot.Runner
	// Folders, Projects, and Options are the ones of this computer.
	Folders  session.Folders
	Projects func() []session.Project
	Options  func() session.Options
	// Locked returns why nobody may use FoxTerm now, or nil.
	Locked func() error
	// OnChange is called when Overview may return something else, and OnChat when Update does. They must return at once.
	OnChange, OnChat func()
	// Call sends a request to the server of an account, and Home returns the account of the organization that a project belongs
	// to, or "". Without Call, the bots are only on this computer.
	Call func(ctx context.Context, account, method, path string, in, out any) error
	Home func(projectID string) string
	// Computer is the name of this one.
	Computer string
	// Work returns the state of the code in a folder, and Installed why an AI CLI cannot be started, or nil.
	Work      func(folder string) bot.Work
	Installed func(program string) error
	// Idle, Stop, Save, and Poll are the times above, and Push, Beat, and Wait the ones in sync.go. Only tests change them.
	Idle, Stop, Save, Poll, Push, Beat, Wait time.Duration
}

// Service has the bots of this computer. A nil one has none, and does nothing when it is told about something.
type Service struct {
	cfg Config

	// mu is not held while cfg.Projects is called: who removes a project may wait for ProjectRemoved.
	mu   sync.Mutex
	bots []bot.Bot
	// chats has all of them, by their ID.
	chats map[string]*chat
	// trusted has the folder of each project that the user trusts for bots.
	trusted map[string]string
	// broken is why the file could not be read. It is not written then.
	broken error
	// queue has the chats that wait until fewer bots work.
	queue []*chat
	// shown is the chat that the window has opened, or nil. changed are its items that the window does not have yet.
	shown   *chat
	changed map[int]bool
	seq     int
	closed  bool
	running sync.WaitGroup

	// sync is what this computer knows about the server, and link how it talks to it now. See sync.go.
	sync syncing
	link link
	// exchanging is held while something is sent or received, also by Continue. It comes before mu.
	exchanging sync.Mutex
}

type saved struct {
	Bots    []bot.Bot         `json:"bots"`
	Chats   []bot.Chat        `json:"chats"`
	Trusted map[string]string `json:"trusted"`
	Sync    syncing           `json:"sync,omitzero"`
}

func New(cfg Config) *Service {
	set := func(d *time.Duration, usual time.Duration) {
		if *d == 0 {
			*d = usual
		}
	}
	set(&cfg.Idle, idleTime)
	set(&cfg.Stop, stopTime)
	set(&cfg.Save, saveTime)
	set(&cfg.Poll, pollTime)
	set(&cfg.Push, pushTime)
	set(&cfg.Beat, api.BotBeat)
	set(&cfg.Wait, waitTime)
	cfg.Computer = bot.ComputerName(cfg.Computer)
	if cfg.Home == nil {
		cfg.Home = func(string) string { return "" }
	}
	if cfg.Work == nil {
		cfg.Work = func(string) bot.Work { return bot.Work{} }
	}
	if cfg.Installed == nil {
		cfg.Installed = func(string) error { return nil }
	}
	s := &Service{cfg: cfg, link: newLink(), chats: map[string]*chat{}, trusted: map[string]string{}, changed: map[int]bool{}}
	body, err := cfg.File.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	if err != nil {
		s.broken = err
		return s
	}
	var file saved
	if err := json.Unmarshal(body, &file); err != nil {
		to, moved := cfg.File.SetAside()
		log.Printf("the list of bots is corrupt, moved to %s: %v", to, err)
		s.broken = moved
		return s
	}
	for _, b := range file.Bots {
		// Someone may have edited the file.
		if p, err := b.Tidy(); err == nil && b.ID != "" && s.botLocked(b.ID) == nil {
			b.Profile = p
			s.bots = append(s.bots, b)
		}
	}
	for _, c := range file.Chats {
		if c.ID != "" && s.botLocked(c.BotID) != nil {
			s.chats[c.ID] = &chat{Chat: c, status: bot.Idle}
		}
	}
	for id, folder := range file.Trusted {
		s.trusted[id] = folder
	}
	s.sync = file.Sync
	if s.sync.Skipped {
		s.sync.Last, s.sync.Skipped = 0, false // this version may know more
	}
	return s
}

// keepLocked writes the list. What is in memory counts also if that fails, so that a full disk does not stop a bot.
func (s *Service) keepLocked() error {
	s.poke()
	return s.writeLocked()
}

// writeLocked is keepLocked for what is no news for the server.
func (s *Service) writeLocked() error {
	err := s.broken
	if err == nil {
		file := saved{Bots: s.bots, Chats: []bot.Chat{}, Trusted: s.trusted, Sync: s.sync}
		for _, c := range s.chats {
			file.Chats = append(file.Chats, c.Chat)
		}
		slices.SortFunc(file.Chats, func(a, b bot.Chat) int { return strings.Compare(a.ID, b.ID) })
		var body []byte
		if body, err = json.MarshalIndent(file, "", "  "); err == nil {
			err = s.cfg.File.Write(body)
		}
	}
	if err != nil {
		return fmt.Errorf("Cannot save the bots: %w", err)
	}
	return nil
}

func (s *Service) keepOrLogLocked() {
	if err := s.keepLocked(); err != nil {
		log.Print(err)
	}
}

func (s *Service) botLocked(id string) *bot.Bot {
	for i := range s.bots {
		if s.bots[i].ID == id {
			return &s.bots[i]
		}
	}
	return nil
}

// open reports whether the user may use the bots now.
func (s *Service) open() error { return s.cfg.Locked() }

var (
	errNoBot  = errors.New("The bot has been deleted.")
	errNoChat = errors.New("The chat has been deleted.")
)

// Create makes a bot, and returns its ID.
func (s *Service) Create(p bot.Profile) (string, error) {
	if err := s.open(); err != nil {
		return "", err
	}
	p, err := p.Tidy()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.freeLocked(p.Name, ""); err != nil {
		return "", err
	}
	b := bot.Bot{ID: rand.Text(), Profile: p, Created: time.Now()}
	before := s.bots
	s.bots = append(slices.Clone(s.bots), b)
	if err := s.keepLocked(); err != nil {
		s.bots = before
		return "", err
	}
	s.cfg.OnChange()
	return b.ID, nil
}

func (s *Service) freeLocked(name, except string) error {
	if slices.ContainsFunc(s.bots, func(b bot.Bot) bool { return b.Name == name && b.ID != except }) {
		return fmt.Errorf("There is already a bot with the name %s.", name)
	}
	return nil
}

// Edit changes a bot. It counts from the next message on, in all of its chats.
func (s *Service) Edit(id string, p bot.Profile) error {
	if err := s.open(); err != nil {
		return err
	}
	p, err := p.Tidy()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.botLocked(id)
	if b == nil {
		return errNoBot
	}
	if p.Kind != b.Kind {
		return errors.New("A bot cannot move to another AI CLI. Create a new one instead.")
	}
	if err := s.freeLocked(p.Name, id); err != nil {
		return err
	}
	before := b.Profile
	b.Profile = p
	if err := s.keepLocked(); err != nil {
		b.Profile = before
		return err
	}
	s.cfg.OnChange()
	return nil
}

// Delete deletes a bot with all of its chats. Files that it has made stay, also the ones in its own folder.
func (s *Service) Delete(id string) error {
	if err := s.open(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.botLocked(id) == nil {
		return errNoBot
	}
	s.goneLocked(id)
	return s.dropBotLocked(id)
}

// DeleteChat deletes what was said in a chat.
func (s *Service) DeleteChat(id string) error {
	if err := s.open(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[id]
	if c == nil {
		return errNoChat
	}
	if c.Sharing.Once {
		s.sync.GoneChats = append(s.sync.GoneChats, id)
	}
	return s.forgetLocked(func(c *chat) bool { return c.ID == id })
}

// dropBotLocked deletes a bot with its chats on this computer.
func (s *Service) dropBotLocked(id string) error {
	s.bots = slices.DeleteFunc(slices.Clone(s.bots), func(b bot.Bot) bool { return b.ID == id })
	return s.forgetLocked(func(c *chat) bool { return c.BotID == id })
}

// forgetLocked deletes chats, and ends their programs.
func (s *Service) forgetLocked(which func(*chat) bool) error {
	var failed error
	for id, c := range s.chats {
		if !which(c) {
			continue
		}
		s.endLocked(c, true)
		delete(s.chats, id)
		if s.shown == c {
			s.shown = nil
		}
		failed = errors.Join(failed, s.cfg.Chats.Delete(id))
	}
	s.queue = slices.DeleteFunc(s.queue, which)
	failed = errors.Join(s.keepLocked(), failed)
	s.nextLocked()
	s.cfg.OnChange()
	return failed
}

func find(list []session.Project, id string) (session.Project, bool) {
	if i := slices.IndexFunc(list, func(p session.Project) bool { return p.ID == id }); i >= 0 {
		return list[i], true
	}
	return session.Project{}, false
}

// Trust says that bots may work in the folder of a project, where its settings and hooks apply at once. It counts for all bots,
// until the project has another folder.
func (s *Service) Trust(projectID string) error {
	if err := s.open(); err != nil {
		return err
	}
	p, ok := find(s.cfg.Projects(), projectID)
	if !ok {
		return errNoProject
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trusted[projectID] = p.Path
	if err := s.keepLocked(); err != nil {
		delete(s.trusted, projectID)
		return err
	}
	s.cfg.OnChange()
	return nil
}

var errNoProject = errors.New("The project has been removed.")

// ProjectRemoved ends the work of the bots in a project that is gone. Their chats can still be read.
func (s *Service) ProjectRemoved(projectID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.trusted[projectID]; ok {
		delete(s.trusted, projectID)
		s.keepOrLogLocked()
	}
	for _, c := range s.chats {
		if c.ProjectID == projectID {
			s.endLocked(c, false)
		}
	}
	s.nextLocked()
	s.cfg.OnChange()
}

// Overview returns the bots and their chats.
func (s *Service) Overview() bot.Overview {
	out := bot.Overview{Bots: []bot.View{}, Trusted: []string{}}
	if s == nil {
		return out
	}
	projects := s.cfg.Projects()
	s.mu.Lock()
	defer s.mu.Unlock()
	out.Sync = s.syncLocked()
	for id, folder := range s.trusted {
		if p, ok := find(projects, id); ok && session.SamePath(p.Path, folder) {
			out.Trusted = append(out.Trusted, id)
		}
	}
	slices.Sort(out.Trusted)
	for _, b := range s.bots {
		v := bot.View{Bot: b, Status: bot.Idle, Chats: []bot.ChatView{}}
		for _, c := range s.chats {
			if c.BotID == b.ID {
				v.Chats = append(v.Chats, s.viewLocked(c, projects))
			}
		}
		slices.SortFunc(v.Chats, func(a, b bot.ChatView) int {
			if c := b.Updated.Compare(a.Updated); c != 0 {
				return c
			}
			return strings.Compare(a.ID, b.ID)
		})
		for _, c := range v.Chats {
			if weight[c.Status] > weight[v.Status] {
				v.Status = c.Status
			}
		}
		out.Bots = append(out.Bots, v)
	}
	return out
}

// weight says which status of its chats a bot has.
var weight = map[bot.Status]int{bot.Idle: 0, bot.Queued: 1, bot.Working: 2, bot.Asking: 3}

// Open shows a chat in the window. Update tells what changes in it from then on. "" shows none.
func (s *Service) Open(id string) (bot.Page, error) {
	if id != "" {
		if err := s.cfg.Locked(); err != nil {
			return bot.Page{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if before := s.shown; before != nil {
		s.shown = nil
		before.restLocked()
	}
	clear(s.changed)
	page := bot.Page{Chat: id, Seq: s.seq, Items: []bot.Item{}}
	if id == "" {
		return page, nil
	}
	c := s.chats[id]
	if c == nil {
		return page, errNoChat
	}
	if err := s.loadLocked(c); err != nil {
		return page, err
	}
	s.shown = c
	if c.Unread {
		c.Unread = false
		if err := s.writeLocked(); err != nil {
			log.Print(err)
		}
		s.cfg.OnChange()
	}
	for _, i := range c.items {
		page.Items = append(page.Items, forWindow(i))
	}
	return page, nil
}

// Update returns what has changed in the open chat since the last call, or false if that is nothing.
func (s *Service) Update() (bot.Update, bool) {
	if s == nil {
		return bot.Update{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shown == nil || len(s.changed) == 0 {
		return bot.Update{}, false
	}
	s.seq++
	out := bot.Update{Chat: s.shown.ID, Seq: s.seq, Items: []bot.Item{}}
	for _, i := range s.shown.items {
		if s.changed[i.ID] {
			out.Items = append(out.Items, forWindow(i))
		}
	}
	clear(s.changed)
	return out, true
}

// forWindow returns a copy of an item without the output of a tool, which can be long, and which hardly anybody reads.
func forWindow(i bot.Item) bot.Item {
	i.Unsent = false
	if i.Tool != nil {
		t := *i.Tool
		t.Output = ""
		i.Tool = &t
	}
	if i.Request != nil {
		r := *i.Request
		i.Request = &r
	}
	return i
}

// Output returns what a tool has returned.
func (s *Service) Output(chatID string, item int) (string, error) {
	if err := s.open(); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[chatID]
	if c == nil {
		return "", errNoChat
	}
	if err := s.loadLocked(c); err != nil {
		return "", err
	}
	if i := c.find(item); i != nil && i.Tool != nil {
		return i.Tool.Output, nil
	}
	return "", nil
}

// Sessions describes the chats like terminals, for the notifications. They have no name of a project, because they are in none of
// its terminals.
func (s *Service) Sessions() []session.Info {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []session.Info
	for _, c := range s.chats {
		b := s.botLocked(c.BotID)
		i := session.Info{ID: c.ID, ProjectID: c.ProjectID, Bot: true, Kind: b.Kind, Name: b.Name, Status: session.Idle, LastMessage: c.Preview, Turn: c.turn}
		switch c.status {
		case bot.Working, bot.Queued:
			i.Status = session.Working
		case bot.Asking:
			i.Status = session.Permission
			if r := c.request(); r != nil {
				i.Waiting = []string{r.Name + ": " + r.Text}
			}
		}
		out = append(out, i)
	}
	return out
}

// Waiting returns how many bots wait for the user.
func (s *Service) Waiting() int {
	n := 0
	for _, b := range s.Overview().Bots {
		if b.Status == bot.Asking {
			n++
		}
	}
	return n
}

// Busy reports whether a bot works, or waits for the user or for its turn. Quitting would end that.
func (s *Service) Busy() bool {
	return slices.ContainsFunc(s.Overview().Bots, func(b bot.View) bool { return b.Status != bot.Idle })
}

// AgentOf returns the bot that one of these processes belongs to. It only tells who it is, so that FoxTerm knows
// its project, and does not take it for a session.
func (s *Service) AgentOf(pids []int) (bot.Agent, bool) {
	if s == nil {
		return bot.Agent{}, false
	}
	s.mu.Lock()
	var found bot.Chat
	var a bot.Agent
	for _, c := range s.chats {
		if c.process != nil && slices.Contains(pids, c.process.Pid()) {
			b := s.botLocked(c.BotID)
			found, a = c.Chat, bot.Agent{Chat: c.ID, Name: b.Name, Kind: b.Kind}
		}
	}
	s.mu.Unlock()
	if a.Chat == "" {
		return a, false
	}
	if p, ok := find(s.cfg.Projects(), found.ProjectID); ok && found.ProjectID != "" && session.SamePath(p.Path, found.Folder) {
		a.Project = &p
	}
	return a, true
}

// Close ends all programs, and starts none after that. What still waits for the user is not allowed.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed, s.queue = true, nil
	for _, c := range s.chats {
		s.endLocked(c, false)
	}
	s.keepOrLogLocked()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.running.Wait(); s.hangUp(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeTime):
	}
	s.link.stop()
}
