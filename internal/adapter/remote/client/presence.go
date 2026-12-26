package client

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
)

const (
	// lifeEvery is how often a host with api.FeaturePresence hears from this computer. Without it, others
	// there would not be shown this one, see the host.
	lifeEvery = time.Second
	// reportEvery limits how often the host is told where the user is. The last place counts.
	reportEvery = 100 * time.Millisecond
	// maxPeople is more than a host takes connections.
	maxPeople = 128
	// maxScroll is more lines than a terminal keeps.
	maxScroll = 1 << 20
)

// present tells the host where the user is, and keeps giving a sign of life, until the connection ends.
func (c *Client) present(l *link) {
	beat := time.NewTicker(lifeEvery)
	defer beat.Stop()
	follows := slices.Contains(l.features, api.FeatureFollow)
	var told *api.PresenceArgs
	for {
		c.mu.Lock()
		place := c.place
		c.mu.Unlock()
		if !follows {
			// A host that does not know these refuses the whole message.
			place.Follow, place.Scroll = "", 0
		}
		if told == nil || *told != place {
			l.tell(api.Presence, place)
			told = &place
			select {
			case <-time.After(reportEvery):
				continue
			case <-l.done:
				return
			}
		}
		select {
		case <-l.placed:
		case <-beat.C:
			l.tell(api.Ping, nil) // without an ID, so it is not answered
		case <-l.done:
			return
		}
	}
}

// SetPresence records where the user is on this computer, with the IDs of the host. The host is told
// now, and again for every connection.
func (c *Client) SetPresence(place api.PresenceArgs) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.place = place
	if c.link != nil {
		select {
		case c.link.placed <- struct{}{}:
		default:
		}
	}
}

// People returns who is connected to the host, with the IDs that this computer uses. It is empty while
// there is no connection.
func (c *Client) People() []api.Someone {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := slices.Clone(c.people)
	for i := range out {
		p := &out[i]
		if p.ID == api.HostWindow {
			p.Device = c.host.Name // what the user here calls that computer
		}
		for _, id := range []*string{&p.Project, &p.Terminal, &p.Typing} {
			if *id != "" {
				*id = c.prefix + *id
			}
		}
	}
	return out
}

func (c *Client) setPeople(list []api.Someone) {
	c.mu.Lock()
	changed := len(c.people) > 0 || len(list) > 0
	c.people = list
	c.mu.Unlock()
	if changed && c.cfg.OnPresence != nil {
		c.cfg.OnPresence()
	}
}

// cleanPeople makes what another computer says about people safe to show.
func cleanPeople(list []api.Someone) []api.Someone {
	list = list[:min(len(list), maxPeople)]
	seen := map[string]bool{}
	out := []api.Someone{}
	for _, p := range list {
		for _, s := range []*string{&p.ID, &p.Device, &p.Person.ID, &p.Person.Name, &p.Project, &p.Terminal, &p.Typing} {
			*s = access.CleanName(*s)
		}
		p.Device = cmp.Or(p.Device, "Unnamed")
		p.Scroll = min(max(p.Scroll, 0), maxScroll)
		if p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	return out
}

// SetPresence records where the user of this computer is: a project and a terminal of any computer, or
// neither, and how far that terminal is scrolled up. Each computer only learns about a place on it, and
// nothing if hide is set.
func (c *Computers) SetPresence(project, terminal string, scroll int, hide bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.place.project, c.place.terminal, c.place.scroll, c.place.hide = project, terminal, scroll, hide
	c.tellLocked()
}

// SetFollow records whose view the user follows: a person in the People of a computer, or nobody if person is
// "" or the computer is not one of these. Only that computer is told.
func (c *Computers) SetFollow(computer, person string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.place.followOn, c.place.follow = computer, person
	c.tellLocked()
}

func (c *Computers) tellLocked() {
	for id, one := range c.clients {
		one.SetPresence(c.place.on(id))
	}
}

// People returns who is connected to each computer, by its ID.
func (c *Computers) People() map[string][]api.Someone {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string][]api.Someone{}
	for id, one := range c.clients {
		if list := one.People(); len(list) > 0 {
			out[id] = list
		}
	}
	return out
}

// place is what Computers.SetPresence and Computers.SetFollow were told.
type place struct {
	project, terminal string
	scroll            int
	hide              bool
	followOn, follow  string
}

// on returns what a computer learns of the place.
func (p place) on(computer string) api.PresenceArgs {
	out := api.PresenceArgs{Hide: p.hide}
	if p.followOn == computer {
		out.Follow = p.follow
	}
	if id, ok := strings.CutPrefix(p.project, computer+":"); ok && !p.hide {
		out.Project = id
		out.Terminal, ok = strings.CutPrefix(p.terminal, computer+":")
		if ok {
			out.Scroll = p.scroll
		} else {
			out.Terminal = ""
		}
	}
	return out
}
