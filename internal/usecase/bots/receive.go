package bots

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net/url"
	"slices"
	"strconv"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
)

var errSense = errors.New("The server has sent something about the bots that makes no sense.")

func after(path string, n int64, all bool) string {
	q := url.Values{api.ParamAfter: {strconv.FormatInt(n, 10)}}
	if all {
		q.Set(api.ParamAll, "1")
	}
	return path + "?" + q.Encode()
}

// changes are all pages of api.BotChanges together.
type changes struct {
	tag   string
	last  int64
	bots  []api.Bot
	chats []api.BotChat
	// full means that they are everything that the server has, and reset that it does not know what this computer thought it did.
	full, reset bool
}

// pull gets the bots and chats that have changed, and then all of that counts at once.
func (s *Service) pull(ctx context.Context, account string) error {
	s.mu.Lock()
	tag := s.sync.Tag
	got := changes{last: s.sync.Last, full: s.sync.Last == 0}
	s.mu.Unlock()
	for more := true; more; {
		var next api.BotChanges
		if err := s.call(ctx, account, "GET", after(api.PathBots, got.last, false), nil, &next); err != nil {
			return err
		}
		if tag != next.Tag && !(tag == "" && got.last == 0) {
			got = changes{full: true, reset: true}
			tag = next.Tag
			if next.Tag != "" {
				continue // from the beginning
			}
			next = api.BotChanges{} // the server has forgotten the person
		}
		if next.Last < got.last || next.More && next.Last == got.last {
			return errSense
		}
		tag, got.tag, got.last, more = next.Tag, next.Tag, next.Last, next.More
		got.bots, got.chats = append(got.bots, next.Bots...), append(got.chats, next.Chats...)
		if len(got.bots) > 2*api.MaxBotChats || len(got.chats) > 20*api.MaxBotChats {
			return errSense
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sync.Account != account || s.link.ctx.Err() != nil {
		return errAgain
	}
	err := s.receivedLocked(got)
	s.nextLocked()
	s.cfg.OnChange()
	return err
}

// receivedLocked never begins a turn: who runs the server must not be able to make a bot do something.
func (s *Service) receivedLocked(got changes) error {
	if got.reset {
		s.sync.Bots, s.sync.GoneBots, s.sync.GoneChats = nil, nil, nil
		for _, c := range s.chats {
			h := &c.Sharing
			h.Shared, h.Retake, h.Change, h.Has, h.Got, h.Sent, h.SentBusy = false, false, 0, 0, 0, "", false
		}
	}
	if s.sync.Bots == nil {
		s.sync.Bots = map[string]string{}
	}
	var failed error
	named := map[string]bool{}
	for _, in := range got.bots {
		if !api.WikiID(in.ID) {
			return errSense
		}
		named[in.ID] = true
		if slices.Contains(s.sync.GoneBots, in.ID) {
			continue
		}
		here := s.botLocked(in.ID)
		if in.Deleted {
			if delete(s.sync.Bots, in.ID); here != nil {
				failed = errors.Join(failed, s.dropBotLocked(in.ID))
			}
			continue
		}
		b, err := bot.ReadBot(in.ID, in.Body)
		switch {
		case err != nil || here != nil && here.Kind != b.Kind:
			s.sync.Skipped = true
			continue
		case here == nil:
			s.bots = append(s.bots, b)
		case s.sync.Bots[in.ID] != digest(botBody(*here)):
			continue // the user has changed it here since, which is sent next
		default:
			*here = b
		}
		s.sync.Bots[in.ID] = digest(botBody(b))
	}
	bot.Rename(s.bots) // who has another name now is sent next
	named2 := map[string]bool{}
	for _, in := range got.chats {
		if !api.WikiID(in.ID) {
			return errSense
		}
		named2[in.ID] = true
		if slices.Contains(s.sync.GoneChats, in.ID) {
			continue
		}
		if in.Deleted {
			if s.chats[in.ID] != nil {
				failed = errors.Join(failed, s.forgetLocked(func(c *chat) bool { return c.ID == in.ID }))
			}
			continue
		}
		if s.botLocked(in.Bot) == nil {
			s.sync.Skipped = s.sync.Skipped || !slices.Contains(s.sync.GoneBots, in.Bot)
			continue
		}
		s.receivedChatLocked(in)
	}
	if got.full {
		for id := range s.sync.Bots {
			if !named[id] {
				delete(s.sync.Bots, id)
			}
		}
		for id, c := range s.chats {
			if !named2[id] {
				c.Sharing.Shared = false
			}
		}
	}
	s.sync.Tag, s.sync.Last = got.tag, got.last
	return errors.Join(failed, s.writeLocked())
}

func (s *Service) receivedChatLocked(in api.BotChat) {
	c := s.chats[in.ID]
	if c == nil {
		c = &chat{Chat: bot.Chat{ID: in.ID, BotID: in.Bot, Sharing: bot.Sharing{Elsewhere: true}}, status: bot.Idle}
		s.chats[in.ID] = c
	}
	h := &c.Sharing
	if !h.Elsewhere {
		switch {
		case in.Mine || in.Computer == "":
			h.Once, h.Change, h.Has = true, in.Change, in.Change
			return
		case in.Change == h.Change:
			h.Retake = true // nobody has touched it, so it is this computer under the key that it had before
			return
		}
		// The user has gone on with it at another computer. What only this one has becomes a chat of its own.
		s.endLocked(c, true)
		if h.Unsent || !h.Once {
			s.copyLocked(c)
		}
		*h = bot.Sharing{Elsewhere: true, Got: h.Got}
	}
	if err := c.Take(in.Body); err != nil {
		log.Printf("cannot read a chat of the server: %v", err)
	}
	h.Once, h.Shared, h.Unsent, h.Retake, h.Busy, h.Change = true, true, false, false, in.Busy, in.Change
	if name := bot.ComputerName(in.Computer); name != "" && (!in.Mine || h.Computer == "") {
		h.Computer = name
	}
}

// copyLocked moves what was said into a new chat, so that the other one can be what it is on the server.
func (s *Service) copyLocked(c *chat) {
	if err := s.loadLocked(c); err != nil {
		log.Print(err)
		return
	}
	n := &chat{Chat: c.Chat, status: bot.Idle, items: c.items, loaded: true, paused: true}
	n.ID, n.Copy, n.Sharing = rand.Text(), true, bot.Sharing{Unsent: true}
	n.Given = slices.Clone(c.Given)
	for i := range n.items {
		n.items[i].Unsent = true
	}
	s.chats[n.ID] = n
	s.saveLocked(n)
	c.items, c.Conversation, c.Told, c.Missed, c.Before, c.Sharing.Got = nil, "", "", 0, bot.Place{}, 0
	s.saveLocked(c)
	s.reloadLocked(c)
}

// reloadLocked makes the window get all of a chat again.
func (s *Service) reloadLocked(c *chat) {
	if s.shown == c {
		s.seq++
		s.changed[0] = true
		s.cfg.OnChat()
	}
}

// pullItems gets what was said in the chats of other computers.
func (s *Service) pullItems(ctx context.Context, account string) error {
	s.mu.Lock()
	var due []*chat
	for _, c := range s.chats {
		if c.Sharing.Elsewhere && c.Sharing.Shared && c.Sharing.Has != c.Sharing.Change {
			due = append(due, c)
		}
	}
	s.mu.Unlock()
	slices.SortFunc(due, func(a, b *chat) int { return b.Updated.Compare(a.Updated) })
	for _, c := range due {
		if err := s.pullChat(ctx, account, c); code(err) == api.CodeNotFound {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.againLocked()
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) pullChat(ctx context.Context, account string, c *chat) error {
	s.mu.Lock()
	got, has := c.Sharing.Got, c.Sharing.Change
	s.mu.Unlock()
	// This computer may have sent a part of them, and then lost it.
	all := got == 0
	var items []bot.Item
	skipped := false
	for more := true; more; {
		var next api.BotItems
		if err := s.call(ctx, account, "GET", after(org.Path(api.PathBotItems, c.ID), got, all), nil, &next); err != nil {
			return err
		}
		if next.Last < got || next.More && next.Last == got {
			return errSense
		}
		got, more = next.Last, next.More
		for _, one := range next.Items {
			i, err := bot.ReadItem(one.ID, one.Body)
			if err != nil || one.ID < 1 || one.ID > api.MaxBotItem {
				skipped = true
				continue
			}
			items = append(items, i)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chats[c.ID] != c || !c.Sharing.Elsewhere {
		return nil
	}
	if err := s.loadLocked(c); err != nil {
		if !all {
			return err
		}
		log.Print(err)
		c.items, c.loaded = nil, true
	}
	for _, i := range items {
		at, known := slices.BinarySearchFunc(c.items, i.ID, func(i bot.Item, id int) int { return i.ID - id })
		if known {
			c.items[at] = i
		} else {
			c.items = slices.Insert(c.items, at, i)
			if c.Missed == 0 || i.ID < c.Missed {
				c.Missed = i.ID
			}
		}
		if s.shown == c {
			s.changed[i.ID] = true
		}
	}
	if c.Conversation == "" && len(c.items) > 0 {
		c.Missed = c.items[0].ID
	}
	if len(items) > 0 && s.shown == c {
		s.cfg.OnChat()
	}
	c.Sharing.Got, c.Sharing.Has = got, has
	s.sync.Skipped = s.sync.Skipped || skipped
	if err := s.cfg.Chats.Save(c.ID, c.items); err != nil {
		c.Sharing.Got, c.Sharing.Has = 0, 0
		return err
	}
	if s.shown != c {
		c.restLocked()
	}
	return s.writeLocked()
}
