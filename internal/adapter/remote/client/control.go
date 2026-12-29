package client

import (
	"errors"
	"slices"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
)

// The host decides who has control of its terminals, and keeps to it whatever this computer does. Here is
// only what it says about that, and how to ask it.

// maxControls is more than a host has terminals.
const maxControls = 1024

var errNoControl = errors.New("FoxTerm on the other computer is too old for this.")

// Controls returns who has control of terminals of the host, as far as this computer is concerned. It is
// empty while there is no connection.
func (c *Client) Controls() []api.Control {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := slices.Clone(c.controls)
	for i := range out {
		out[i].Terminal = c.prefix + out[i].Terminal
		out[i].Holder, out[i].Asker = c.named(out[i].Holder), c.named(out[i].Asker)
	}
	return out
}

func (c *Client) setControls(list []api.Control) {
	c.mu.Lock()
	changed := len(c.controls) > 0 || len(list) > 0
	c.controls = list
	c.mu.Unlock()
	if changed && c.cfg.OnControl != nil {
		c.cfg.OnControl()
	}
}

// cleanPerson makes what another computer says about a person safe to show. Only the owner has no name.
func cleanPerson(p api.Person) api.Person {
	p.ID, p.Name = access.CleanName(p.ID), access.CleanName(p.Name)
	if p.ID != "" && p.ID != api.OwnerID && p.Name == "" {
		p.Name = "Unnamed"
	}
	return p
}

func cleanControls(list []api.Control) []api.Control {
	list = list[:min(len(list), maxControls)]
	for i := range list {
		c := &list[i]
		c.Terminal, c.Request = access.CleanName(c.Terminal), access.CleanName(c.Request)
		c.Holder, c.Asker = cleanPerson(c.Holder), cleanPerson(c.Asker)
	}
	return list
}

func (c *Client) controlNews(news api.News) {
	if c.cfg.OnControlNews == nil {
		return
	}
	news.Terminal, news.Kind = c.prefix+access.CleanName(news.Terminal), access.CleanName(news.Kind)
	news.By = c.named(news.By)
	c.cfg.OnControlNews(news)
}

// askable returns the number of a viewer, if the host knows about control.
func (c *Client) askable(viewer string) (uint32, error) {
	l, err := c.online()
	if err != nil {
		return 0, err
	}
	if !slices.Contains(l.features, api.FeatureControl) {
		return 0, errNoControl
	}
	return c.number(viewer)
}

// AskControl asks who has control of a terminal of the host to give it up.
func (c *Client) AskControl(_, viewer string) error {
	number, err := c.askable(viewer)
	if err != nil {
		return err
	}
	return c.call(api.ControlAsk, api.OfWatch{Watch: number}, nil)
}

// AnswerControl gives control to who has asked for it, or keeps it.
func (c *Client) AnswerControl(_, viewer, request string, give bool) error {
	number, err := c.askable(viewer)
	if err != nil {
		return err
	}
	return c.call(api.ControlAnswer, api.ControlAnswerArgs{Watch: number, Request: request, Give: give}, nil)
}

// Controls returns who has control of terminals of each computer, by its ID.
func (c *Computers) Controls() map[string][]api.Control {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string][]api.Control{}
	for id, one := range c.clients {
		if list := one.Controls(); len(list) > 0 {
			out[id] = list
		}
	}
	return out
}
