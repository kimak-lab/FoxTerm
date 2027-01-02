package bots

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
)

// chat is a chat with the program that works for it, if there is one.
type chat struct {
	bot.Chat
	status bot.Status
	since  time.Time
	// items are only in memory while they are needed: loaded says whether they are.
	items  []bot.Item
	loaded bool
	// saving is set while there is something that the file does not have.
	saving *time.Timer

	process bot.Process
	launch  bot.Launch
	// turn is the last one that has ended since FoxTerm was opened, or nil.
	turn *session.Turn
	// run is different for each program, so that what an earlier one still tells is ignored.
	run int
	// parts has the item for each ID of the program.
	parts map[string]int
	// about has the item of the tool for each request.
	about map[int]int
	// stopping is set once the user has stopped the turn, and idle while the program waits for a message.
	stopping, idle *time.Timer
	// message is the one that waits for its turn.
	message string
	// allowed are the messages to sessions that the user has allowed in this turn, and that were not sent yet.
	allowed []sending
	// paused means that the user has stopped the bot. Messages of agents then wait for the next one of the user.
	paused bool
	// later is set while messages wait for FoxTerm to be unlocked.
	later *time.Timer
	// caughtUp means that the turn has begun with what the bot has missed, see bot.Chat.Missed.
	caughtUp bool

	// changedAt is when something was different for the first time since the server was told, and toldAt when that was.
	changedAt, toldAt time.Time
	// sending has the items that are on their way, and that were not changed since.
	sending map[int]bool
	// local is why the server does not get the chat.
	local bot.Local
}

func (c *chat) find(id int) *bot.Item {
	// The IDs are in order.
	if i, ok := slices.BinarySearchFunc(c.items, id, func(i bot.Item, id int) int { return i.ID - id }); ok {
		return &c.items[i]
	}
	return nil
}

func (s *Service) viewLocked(c *chat, projects []session.Project) bot.ChatView {
	v := bot.ChatView{
		ID: c.ID, BotID: c.BotID, Title: c.Title, ProjectID: c.ProjectID, Folder: c.Folder, Preview: c.Preview, Updated: c.Updated,
		Unread: c.Unread, Failed: c.Failed, Status: c.status, Closed: c.closed(projects), Since: c.since,
		Project: c.Project, Copy: c.Copy, Request: c.request(),
	}
	if p, ok := find(projects, c.ProjectID); ok {
		v.Project = p.Name
	}
	if c.Sharing.Elsewhere {
		v.Computer, v.Busy = c.Sharing.Computer, c.Sharing.Busy
	} else if s.sync.On {
		v.Unsent, v.Local = s.unsentLocked(c), c.local
	}
	if v.Closed == bot.Elsewhere || v.Closed == bot.NoFolder {
		v.Suggest = s.suggestLocked(c, projects)
	}
	return v
}

// request returns the first one that waits for the user, in short.
func (c *chat) request() *bot.Request {
	if c.status != bot.Asking {
		return nil
	}
	for _, i := range c.items {
		if i.Request != nil && i.Request.State == bot.Open {
			r := *i.Request
			r.Changes, r.Reason = nil, ""
			if r.Text = bot.Preview(r.Text); len(i.Request.Changes) > 0 {
				r.Text = i.Request.Changes[0].Path
			}
			return &r
		}
	}
	return nil
}

func (c *chat) closed(projects []session.Project) bot.Closed {
	switch {
	case c.Sharing.Elsewhere:
		return bot.Elsewhere
	case c.Folder == "":
		return bot.NoFolder
	case c.ProjectID == "":
		return ""
	}
	switch p, ok := find(projects, c.ProjectID); {
	case !ok:
		return bot.ProjectRemoved
	case !session.SamePath(p.Path, c.Folder):
		return bot.ProjectMoved
	}
	return ""
}

func (s *Service) loadLocked(c *chat) error {
	if c.loaded {
		return nil
	}
	items, err := s.cfg.Chats.Load(c.ID)
	if err != nil {
		return fmt.Errorf("Cannot read the chat: %w", err)
	}
	c.items, c.loaded = items, true
	if !c.Sharing.Elsewhere {
		s.settleLocked(c)
	}
	return nil
}

// settleLocked closes what is open although no program works for the chat.
func (s *Service) settleLocked(c *chat) {
	for n := range c.items {
		if c.items[n].Unsettled() {
			bot.Settle(c.items[n : n+1])
			s.touchLocked(c, c.items[n].ID)
		}
	}
}

// restLocked frees the memory of a chat that nobody needs now.
func (c *chat) restLocked() {
	if c.process == nil && c.saving == nil && c.sending == nil && c.status == bot.Idle {
		c.items, c.loaded = nil, false
	}
}

// touchLocked notes that an item is new or different.
func (s *Service) touchLocked(c *chat, item int) {
	s.unsendLocked(c, item)
	if s.shown == c {
		s.changed[item] = true
		s.cfg.OnChat()
	}
	if c.saving == nil {
		c.saving = time.AfterFunc(s.cfg.Save, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if c.saving != nil {
				s.saveLocked(c)
			}
		})
	}
}

func (s *Service) saveLocked(c *chat) {
	if c.saving != nil {
		c.saving.Stop()
		c.saving = nil
	}
	if s.chats[c.ID] != c || !c.loaded {
		return
	}
	if err := s.cfg.Chats.Save(c.ID, c.items); err != nil {
		log.Printf("cannot save a chat: %v", err)
	}
}

func (s *Service) addLocked(c *chat, i bot.Item) int {
	i.ID, i.At = 1, time.Now()
	if i.Kind == bot.Asked || i.Kind == bot.Heard {
		i.Computer = s.cfg.Computer
	}
	if n := len(c.items); n > 0 {
		i.ID = c.items[n-1].ID + 1
	}
	c.items = append(c.items, i)
	s.touchLocked(c, i.ID)
	return i.ID
}

// Send sends a message, and returns the ID of its chat. Without one, it begins a chat.
func (s *Service) Send(m bot.Message) (string, error) {
	if err := s.open(); err != nil {
		return "", err
	}
	text, err := bot.CheckMessage(m.Text)
	if err != nil {
		return "", err
	}
	m.Text = text
	projects := s.cfg.Projects()
	here := s.here(m.ChatID)
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[m.ChatID]
	switch {
	case s.closed:
		return "", errors.New("FoxTerm is closing.")
	case m.ChatID == "":
		if c, err = s.newLocked(m, projects); err != nil {
			return "", err
		}
	case c == nil:
		return "", errNoChat
	case c.status != bot.Idle:
		return "", errors.New("The bot is still working. Send the message when it is done.")
	}
	if err := s.readyLocked(c, projects); err != nil {
		return "", err
	}
	if m.ChatID == "" {
		s.chats[c.ID] = c
	}
	given := append(c.waiting(), s.addLocked(c, bot.Item{Kind: bot.Asked, Text: text}))
	c.Preview = bot.Preview(text)
	s.giveLocked(c, given, here)
	return c.ID, nil
}

func (s *Service) newLocked(m bot.Message, projects []session.Project) (*chat, error) {
	if s.botLocked(m.BotID) == nil {
		return nil, errNoBot
	}
	c := &chat{loaded: true, status: bot.Idle, Chat: bot.Chat{
		ID: rand.Text(), BotID: m.BotID, Title: bot.Title(m.Text), ProjectID: m.ProjectID, Created: time.Now(),
	}}
	if m.ProjectID == "" {
		folder, err := s.cfg.Chats.Folder(m.BotID)
		if err != nil {
			return nil, fmt.Errorf("Cannot make a folder for the bot: %w", err)
		}
		c.Folder = folder
		return c, nil
	}
	p, ok := find(projects, m.ProjectID)
	if !ok {
		return nil, errNoProject
	}
	c.Folder, c.Project = p.Path, p.Name
	return c, nil
}

// readyLocked reports whether a bot can work in the folder of a chat now.
func (s *Service) readyLocked(c *chat, projects []session.Project) error {
	switch {
	case c.Sharing.Elsewhere:
		return errElsewhere(c)
	case c.Folder == "":
		return errNoFolder
	}
	if c.ProjectID != "" {
		p, ok := find(projects, c.ProjectID)
		switch {
		case !ok:
			return errNoProject
		case !session.SamePath(p.Path, c.Folder):
			return errors.New("The project has another folder now. Start a new chat.")
		case !session.SamePath(s.trusted[c.ProjectID], c.Folder):
			return errors.New("You have not trusted this folder for bots yet.")
		}
	}
	if err := s.cfg.Folders.Check(c.Folder); err != nil {
		return err
	}
	return s.loadLocked(c)
}

// Retry sends the last message again, after a turn that has failed. It also gives the bot the messages of agents that wait.
func (s *Service) Retry(id string) error {
	if err := s.open(); err != nil {
		return err
	}
	projects := s.cfg.Projects()
	here := s.here(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[id]
	if c == nil {
		return errNoChat
	}
	if s.closed || c.status != bot.Idle {
		return nil // it was pressed twice
	}
	if err := s.readyLocked(c, projects); err != nil {
		return err
	}
	given := c.waiting()
	if c.Failed {
		for _, i := range slices.Backward(c.items) {
			// An earlier version did not note what the turn has begun with.
			if i.Kind == bot.Asked && (c.Given == nil || slices.Contains(c.Given, i.ID)) {
				given = append(given, i.ID)
				break
			}
		}
	}
	if len(given) > 0 {
		s.giveLocked(c, given, here)
	}
	return nil
}

// askLocked gives a message to the bot, as soon as it is its turn.
func (s *Service) askLocked(c *chat, text string) {
	c.message, c.status, c.Failed, c.Updated, c.since = text, bot.Queued, false, time.Now(), time.Time{}
	s.queue = append(s.queue, c)
	s.keepOrLogLocked()
	s.nextLocked()
	s.cfg.OnChange()
}

// nextLocked begins the turns that wait, as long as not too many bots work.
func (s *Service) nextLocked() {
	working := 0
	for _, c := range s.chats {
		if c.status == bot.Working || c.status == bot.Asking {
			working++
		}
	}
	for len(s.queue) > 0 && working < bot.MaxWorking && !s.closed {
		c := s.queue[0]
		s.queue = s.queue[1:]
		if s.beginLocked(c) {
			working++
		}
	}
}

func (s *Service) beginLocked(c *chat) bool {
	s.wakeLocked(c)
	b, options := s.botLocked(c.BotID), s.cfg.Options()
	l := bot.Launch{
		Kind: b.Kind, Program: options.Claude, Model: b.Model, Mode: b.Mode, Instructions: b.Instructions(), Folder: c.Folder,
		Conversation: c.Conversation, Told: c.Told,
	}
	if b.Kind == session.Codex {
		l.Program = options.Codex
	}
	if c.process != nil {
		before := c.launch
		before.Conversation, before.Told = l.Conversation, l.Told
		if before != l {
			s.dropLocked(c, false)
		}
	}
	if c.process == nil {
		s.makeRoomLocked()
		c.run++
		run := c.run
		s.running.Add(1)
		// What it tells waits for the lock.
		process, err := s.cfg.Runner.Start(l, func(e bot.Event) { s.told(c, run, e) })
		if err != nil {
			s.running.Done()
			why := &bot.Failure{Reason: bot.ReasonOther, Text: err.Error()}
			_ = errors.As(err, &why)
			s.finishLocked(c, why)
			return false
		}
		c.process, c.launch, c.parts, c.about = process, l, map[string]int{}, map[int]int{}
	}
	c.process.Send(c.message)
	c.message = ""
	return true
}

// makeRoomLocked ends the program that has waited longest, if there are as many as may work at the same time. Each of them needs
// a lot of memory.
func (s *Service) makeRoomLocked() {
	n := 0
	var oldest *chat
	for _, c := range s.chats {
		if c.process == nil {
			continue
		}
		n++
		if c.status == bot.Idle && (oldest == nil || c.Updated.Before(oldest.Updated)) {
			oldest = c
		}
	}
	if n >= bot.MaxWorking && oldest != nil {
		s.dropLocked(oldest, false)
	}
}

// dropLocked ends the program of a chat. What it still tells is ignored.
func (s *Service) dropLocked(c *chat, atOnce bool) {
	if c.process == nil {
		return
	}
	if atOnce {
		c.process.Kill()
	} else {
		c.process.Close()
	}
	c.process, c.parts, c.about = nil, nil, nil
	c.run++
	for _, t := range []**time.Timer{&c.idle, &c.stopping} {
		if *t != nil {
			(*t).Stop()
			*t = nil
		}
	}
}

// endLocked ends whatever a chat does, without an answer to what it asks.
func (s *Service) endLocked(c *chat, atOnce bool) {
	busy := c.status != bot.Idle
	s.queue = slices.DeleteFunc(s.queue, func(q *chat) bool { return q == c })
	// One that works would do so until it is done.
	s.dropLocked(c, atOnce || busy)
	if busy {
		s.finishLocked(c, &bot.Failure{Reason: bot.ReasonStopped})
	}
	if c.saving != nil {
		s.saveLocked(c)
	}
}

// Stop ends the turn of a bot, or takes its message back from the queue. It also works while FoxTerm is locked.
func (s *Service) Stop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[id]
	switch {
	case c == nil:
		return errNoChat
	case c.status == bot.Queued:
		c.paused = true
		s.endLocked(c, false)
		s.cfg.OnChange()
	case c.status != bot.Idle && c.stopping == nil:
		run := c.run
		c.paused = true
		c.stopping = time.AfterFunc(s.cfg.Stop, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if c.run == run && c.stopping != nil {
				s.endLocked(c, true)
				s.nextLocked()
				s.cfg.OnChange()
			}
		})
		c.process.Interrupt()
	}
	return nil
}

// Answer allows or refuses what a bot has asked for. Only the first answer counts.
func (s *Service) Answer(chatID string, item int, allow bool) error {
	if err := s.open(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[chatID]
	if c == nil {
		return errNoChat
	}
	i := c.find(item)
	if i == nil || i.Request == nil || i.Request.State != bot.Open || c.process == nil {
		return errors.New("The bot does not wait for this anymore.")
	}
	if allow && !i.Request.Complete {
		return errors.New("FoxTerm does not know what this is about, so it can only be denied.")
	}
	for id, part := range c.parts {
		if part == item && id[0] == asks {
			c.process.Answer(id[1:], allow)
		}
	}
	i.Request.State = bot.Refused
	if allow {
		i.Request.State = bot.Allowed
		if i.Request.To != "" {
			c.allowed = append(c.allowed, sending{i.Request.To, i.Request.Text})
		}
	} else if t := c.find(c.about[item]); t != nil && t.Tool.State == bot.Running {
		t.Tool.State = bot.Denied
		s.touchLocked(c, t.ID)
	}
	s.touchLocked(c, item)
	s.saveLocked(c)
	s.statusLocked(c)
	s.cfg.OnChange()
	return nil
}

// statusLocked sets the status of a chat that works.
func (s *Service) statusLocked(c *chat) {
	c.status = bot.Working
	for _, i := range c.items {
		if i.Request != nil && i.Request.State == bot.Open {
			c.status = bot.Asking
		}
	}
}

// The IDs of a program for different things may be the same, so chat.parts has one of these before each.
const (
	says = 's'
	uses = 'u'
	asks = 'a'
)

// told is called with what a program tells.
func (s *Service) told(c *chat, run int, e bot.Event) {
	_, exited := e.(bot.Exited)
	if exited {
		defer s.running.Done()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.run != run {
		return
	}
	switch e := e.(type) {
	case bot.Started:
		if c.Conversation != e.Conversation || c.Told != c.launch.Instructions {
			c.Conversation, c.Told = e.Conversation, c.launch.Instructions
			s.keepOrLogLocked()
		}
		return
	case bot.Exited:
		s.dropLocked(c, true)
		if c.status != bot.Idle {
			why := e.Why
			if why == nil {
				why = &bot.Failure{Reason: bot.ReasonOther}
			}
			s.finishLocked(c, why)
			s.nextLocked()
			s.cfg.OnChange()
		}
		return
	case bot.Withdrawn:
		if i := c.find(c.parts[string(asks)+e.ID]); i != nil && i.Request.State == bot.Open {
			i.Request.State = bot.Expired
			s.touchLocked(c, i.ID)
			s.statusLocked(c)
			s.cfg.OnChange()
		}
		return
	case bot.Ended:
		if c.status == bot.Idle {
			return
		}
		if e.Why == nil {
			s.answeredLocked(c)
		}
		s.finishLocked(c, e.Why)
		if c.Failed {
			// It may not have got as far as to take messages. A new one continues with the same conversation.
			s.dropLocked(c, false)
			s.nextLocked()
			s.cfg.OnChange()
			return
		}
		c.idle = time.AfterFunc(s.cfg.Idle, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if c.run == run && c.idle != nil {
				s.dropLocked(c, false)
				if s.shown != c {
					c.restLocked()
				}
			}
		})
		s.nextLocked()
		s.cfg.OnChange()
		if len(c.waiting()) > 0 {
			go s.goOn(c.ID)
		}
		return
	}
	s.answeredLocked(c)
	if c.status == bot.Idle {
		switch e := e.(type) {
		case bot.Wrote, bot.Wants:
			// Such as about something that it has started in the background. Nobody waits for it, but it is work.
			s.wakeLocked(c)
		case bot.Tooled:
			if c.parts[string(uses)+e.ID] == 0 {
				return // no end of a turn would follow
			}
		}
	}
	switch e := e.(type) {
	case bot.Wrote:
		i := s.partLocked(c, says, e.ID, bot.Item{Kind: bot.Said})
		i.Text += e.Text
		c.Preview = bot.Preview(i.Text)
	case bot.Finished:
		i := s.partLocked(c, says, e.ID, bot.Item{Kind: bot.Said})
		i.Text = e.Text
		c.Preview = bot.Preview(i.Text)
	case bot.Tooled:
		i := s.partLocked(c, uses, e.ID, bot.Item{Kind: bot.Used})
		denied := i.Tool != nil && i.Tool.State == bot.Denied
		t := e.Tool
		if t.State == bot.Failed && denied {
			t.State = bot.Denied
		}
		i.Tool = &t
	case bot.Wants:
		r := e.Request
		r.State = bot.Open
		i := s.partLocked(c, asks, e.ID, bot.Item{Kind: bot.Permission})
		i.Request = &r
		c.about[i.ID] = c.parts[string(uses)+e.Tool]
		s.statusLocked(c)
		s.saveLocked(c)
		s.cfg.OnChange()
	case bot.Declined:
		s.addLocked(c, bot.Item{Kind: bot.Note, Why: bot.ReasonDeclined, Text: e.What})
	}
}

func (s *Service) wakeLocked(c *chat) {
	c.status, c.since = bot.Working, time.Now()
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
	s.cfg.OnChange()
}

// partLocked returns the item for something that the program tells about, and adds it at the first time.
func (s *Service) partLocked(c *chat, kind rune, id string, i bot.Item) *bot.Item {
	key := string(kind) + id
	n, ok := c.parts[key]
	if !ok {
		n = s.addLocked(c, i)
		c.parts[key] = n
	} else {
		s.touchLocked(c, n)
	}
	return c.find(n)
}

// finishLocked ends a turn. why is nil if the bot was done.
func (s *Service) finishLocked(c *chat, why *bot.Failure) {
	if c.stopping != nil {
		c.stopping.Stop()
		c.stopping = nil
		if why != nil {
			why = &bot.Failure{Reason: bot.ReasonStopped}
		}
	}
	// What is still open counts as not allowed.
	for i := range c.items {
		one := &c.items[i]
		if one.Request != nil && one.Request.State == bot.Open || one.Tool != nil && one.Tool.State == bot.Running {
			bot.Settle(c.items[i : i+1])
			s.touchLocked(c, one.ID)
		}
	}
	if why != nil {
		s.addLocked(c, bot.Item{Kind: bot.Note, Why: why.Reason, Text: why.Text})
	}
	turn := session.Turn{Number: 1, Started: c.since, Ended: time.Now(), End: session.TurnFinished}
	if c.turn != nil {
		turn.Number = c.turn.Number + 1
	}
	if why != nil {
		if turn.End = session.TurnFailed; why.Reason == bot.ReasonStopped {
			turn.End = session.TurnInterrupted
		}
	}
	c.turn = &turn
	c.Failed = why != nil && why.Reason != bot.ReasonStopped
	if c.Failed || c.message != "" {
		s.takeBackLocked(c)
	}
	c.status, c.message, c.since, c.Updated, c.allowed = bot.Idle, "", time.Time{}, turn.Ended, nil
	c.Unread = s.shown != c && (why == nil || c.Failed)
	c.caughtUp = false
	s.saveLocked(c)
	s.keepOrLogLocked()
	s.lookLocked(c)
}
