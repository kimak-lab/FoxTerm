package bots

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
)

// A bot and the agents in terminals talk by message. What an agent sends is an item of the chat at once, and begins a turn as
// soon as the bot has nothing else to do. Nobody watches the terminals: an agent that does not answer is not noticed.

// sending is a message of a bot to a session, as the card of the chat has shown it.
type sending struct{ to, text string }

// Allowed is the one of bot.Agents.
func (s *Service) Allowed(chatID, to, text string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[chatID]
	if c == nil {
		return false
	}
	i := slices.Index(c.allowed, sending{bot.Reveal(to), bot.Reveal(text)})
	if i < 0 {
		return false
	}
	c.allowed = slices.Delete(c.allowed, i, i+1)
	return true
}

// ChatAt is the one of bot.Agents. The name does not count, because the user can have changed it since.
func (s *Service) ChatAt(address string) string {
	_, id, ok := strings.Cut(address, "/")
	if s == nil || !ok || !bot.IsAddress(address) {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.chats {
		if bot.Address("", c.ID) == bot.Address("", id) {
			return c.ID
		}
	}
	return ""
}

// Hear is the one of bot.Agents.
func (s *Service) Hear(chatID, from, text string) error {
	if s == nil {
		return errNoChat
	}
	if err := s.open(); err != nil {
		return err
	}
	if err := session.CheckMark(text); err != nil {
		return err
	}
	text, err := bot.CheckMessage(text)
	if err != nil {
		return err
	}
	if err := s.hear(chatID, from, text, s.cfg.Projects()); err != nil {
		return err
	}
	s.goOn(chatID)
	return nil
}

func (s *Service) hear(chatID, from, text string, projects []session.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[chatID]
	switch {
	case c == nil:
		return errNoChat
	case s.closed:
		return errors.New("FoxTerm is closing.")
	case c.Sharing.Elsewhere:
		return fmt.Errorf("The user has gone on with this chat on another computer, %s, which you cannot reach. The bot does not get your message.", c.Sharing.Computer)
	case c.closed(projects) != "":
		return errors.New("The bot cannot work in this chat anymore, because its project has changed.")
	}
	if err := s.loadLocked(c); err != nil {
		return err
	}
	if n := c.waitingItems(); n >= bot.MaxHeard {
		return fmt.Errorf("%d messages are waiting for the bot already. Wait until it has read them.", n)
	}
	s.addLocked(c, bot.Item{Kind: bot.Heard, From: from, Text: text, Waiting: true})
	c.Preview, c.Updated, c.Unread = bot.Preview(text), time.Now(), s.shown != c
	s.keepOrLogLocked()
	s.cfg.OnChange()
	return nil
}

func (c *chat) waitingItems() (n int) {
	for _, i := range c.items {
		if i.Waiting {
			n++
		}
	}
	return n
}

// waiting returns the IDs of the messages of agents that the bot gets next.
func (c *chat) waiting() []int {
	var ids []int
	for _, i := range c.items {
		if i.Waiting && len(ids) < bot.MaxGiven {
			ids = append(ids, i.ID)
		}
	}
	return ids
}

// goOn begins a turn with the messages that wait, if the bot has nothing else to do. After a failure or Stop, the user decides
// when it goes on.
func (s *Service) goOn(chatID string) {
	locked, projects := s.open(), s.cfg.Projects()
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chats[chatID]
	if c == nil || s.closed || c.status != bot.Idle || c.paused || c.Failed {
		return
	}
	if locked != nil {
		if c.later == nil {
			c.later = time.AfterFunc(s.cfg.Poll, func() {
				s.mu.Lock()
				c.later = nil
				s.mu.Unlock()
				s.goOn(chatID)
			})
		}
		return
	}
	// Otherwise, they wait for the next message of the user, who then hears what is wrong. That is also how a bot goes on that
	// was on another computer: what comes from there must not begin anything.
	if c.Missed == 0 && s.readyLocked(c, projects) == nil && len(c.waiting()) > 0 {
		s.giveLocked(c, c.waiting(), bot.Work{})
	}
}

// giveLocked begins a turn with these items. here is the state of the code if the bot has missed something.
func (s *Service) giveLocked(c *chat, ids []int, here bot.Work) {
	slices.Sort(ids)
	var items []bot.Item
	for _, id := range ids {
		i := c.find(id)
		if i.Waiting {
			i.Waiting = false
			s.touchLocked(c, id)
		}
		items = append(items, *i)
	}
	c.Given, c.paused = ids, false
	before := ""
	if c.caughtUp = c.Missed != 0; c.caughtUp {
		before = s.movedLocked(c, ids, here)
	}
	s.askLocked(c, bot.Prompt(before, items))
}

// takeBackLocked lets the messages of agents wait again that the last turn has begun with.
func (s *Service) takeBackLocked(c *chat) {
	for _, id := range c.Given {
		if i := c.find(id); i != nil && i.Kind == bot.Heard {
			i.Waiting = true
			s.touchLocked(c, id)
		}
	}
}
