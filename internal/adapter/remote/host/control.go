package host

import (
	"bytes"
	"slices"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
)

// Package session decides who has control of a terminal, and enforces it. Here, devices and the app window
// are told what concerns them, and the moves of control between persons are logged. Agents have no
// operation for any of it.

// identify returns the person who uses a device.
func (s *Server) identify(device string) session.Person {
	if d, ok := s.cfg.Access.Device(device); ok && s.cfg.Identify != nil {
		return s.cfg.Identify(d)
	}
	return session.Person{}
}

// seat is where the user of a device types from, on this connection.
func (c *conn) seat() session.Seat {
	return session.Seat{Person: c.server.identify(c.device), Device: c.device, Connection: c.link}
}

func apiPerson(p session.Person) api.Person {
	if p.Owner() {
		return api.Person{ID: api.OwnerID}
	}
	return api.Person{ID: p.ID, Name: access.CleanName(p.Name)}
}

// Controls returns who has control, as the app window of this computer is told.
func (s *Server) Controls() []api.Control {
	return s.controlsFor(everyProject, session.Person{})
}

// controlsFor returns what a device, or the app window here, is told about control: the terminals that
// another person has control of, and the ones of its own person that someone asks for. So the owner
// alone on several computers is told nothing.
func (s *Server) controlsFor(sees func(project string) bool, me session.Person) []api.Control {
	out := []api.Control{}
	for _, c := range s.cfg.Manager.Controls() {
		yours := c.Holder.Person.ID == me.ID
		if yours && c.Request == "" || !sees(c.ProjectID) {
			continue
		}
		one := api.Control{Terminal: c.Terminal, Holder: apiPerson(c.Holder.Person), Yours: yours, MayTake: !yours && me.Owner()}
		switch {
		case c.Request == "":
		case yours:
			one.Request, one.Asker = c.Request, apiPerson(c.Asker.Person)
		case c.Asker.Person.ID == me.ID:
			one.Asked = true
		}
		out = append(out, one)
	}
	return out
}

// Controlled logs what has happened with control of a terminal, and tells who it concerns.
func (s *Server) Controlled(e session.ControlEvent) {
	s.logControl(e)
	s.sendNews(e)
	s.mu.Lock()
	for _, c := range s.conns {
		wake(c.controls)
	}
	for _, g := range s.guests {
		wake(g.controls)
	}
	s.mu.Unlock()
	s.cfg.OnControl()
}

// logControl writes a move of control between persons, and what leads to one, with the names of both.
// What was typed is not part of an event, so it cannot end up here.
func (s *Server) logControl(e session.ControlEvent) {
	if e.Kind == session.ControlChanged || e.Kind == session.ControlFree {
		return
	}
	name := func(seat session.Seat) string {
		if seat.Person.Owner() {
			return string(access.Owner)
		}
		return access.CleanName(seat.Person.Name)
	}
	out := access.Event{Event: "control-" + string(e.Kind), Result: "ok", Person: name(e.By), DeviceID: e.By.Device}
	if d, ok := s.cfg.Access.Device(e.By.Device); ok {
		out.Device = d.Name
	}
	s.mu.Lock()
	for _, c := range s.conns {
		if c.link == e.By.Connection {
			out.Address = c.address
		}
	}
	guests := slices.Clone(s.guests)
	s.mu.Unlock()
	// The log of the organization has who can type now, or wants to: who was given control, not who gave it.
	about := e.By
	if e.Kind == session.ControlGive && e.Other != nil {
		about = *e.Other
	}
	for _, g := range guests {
		who := g.event("", "")
		if g.link == about.Connection {
			out.Guest, out.GuestDevice = who.Guest, who.GuestDevice
		}
		if g.link == e.By.Connection {
			out.Address, out.Person, out.DeviceID = g.address, who.Person, who.DeviceID
		}
	}
	if e.Other != nil {
		out.Other = name(*e.Other)
	}
	for _, p := range s.cfg.Manager.Projects() {
		for _, t := range p.Terminals {
			if t.ID == e.Terminal {
				out.Project, out.ProjectID, out.Terminal = p.Name, p.ID, t.Name
			}
		}
	}
	s.log(out)
}

// sendNews tells the person that an event is about, on every device of theirs. That is never the owner in
// the app window here: nobody can take control from them, and they do not have to ask.
func (s *Server) sendNews(e session.ControlEvent) {
	var to *session.Seat
	var news api.News
	switch e.Kind {
	case session.ControlTakeOver:
		to, news = e.Other, api.News{Kind: api.NewsTaken, By: apiPerson(e.By.Person)}
	case session.ControlGive:
		to, news = e.Other, api.News{Kind: api.NewsGiven, By: apiPerson(e.By.Person)}
	case session.ControlKeep:
		to, news = e.Other, api.News{Kind: api.NewsKept, By: apiPerson(e.By.Person)}
	case session.ControlFree:
		to, news = &e.By, api.News{Kind: api.NewsFree}
		if e.Other != nil {
			news.By = apiPerson(e.Other.Person)
		}
	}
	if to == nil {
		return
	}
	news.Terminal = e.Terminal
	for _, g := range s.allGuests() {
		if !g.screenOnly && g.person().ID == to.Person.ID && g.may("input")(e.ProjectID) {
			g.tellNews(news)
		}
	}
	message := api.Message{Event: api.ControlNews, Data: marshal(news)}
	s.mu.Lock()
	conns := slices.Clone(s.conns)
	s.mu.Unlock()
	for _, c := range conns {
		if !c.controlKnown || s.identify(c.device).ID != to.Person.ID ||
			s.cfg.Access.Can(c.device, "projects") != nil || !s.sees(c.device, e.ProjectID) {
			continue
		}
		// Not waited for: this can be the goroutine that reads another connection. It ends with c.
		go c.send(c.first, func(w *wire.Writer) error { return w.JSON(message) })
	}
}

// sendControls sends who has control after every change. At most one list is on its way to the writer,
// and it has what is true when it is written.
func (c *conn) sendControls() {
	for {
		select {
		case <-c.controls:
		case <-c.done:
			return
		}
		c.mu.Lock()
		send := c.controlKnown && c.subscribed && !c.controlled
		c.controlled = c.controlled || send
		c.mu.Unlock()
		if send && !c.send(c.first, c.writeControls) {
			return
		}
	}
}

// writeControls is only called by the goroutine that writes.
func (c *conn) writeControls(w *wire.Writer) error {
	c.mu.Lock()
	c.controlled = false
	c.mu.Unlock()
	if c.server.cfg.Access.Can(c.device, "projects") != nil {
		return nil
	}
	list := c.server.controlsFor(c.maySee, c.server.identify(c.device))
	data := marshal(api.Controls{Terminals: list})
	// Nothing is sent to who has never been told anything.
	if c.sentControls == nil && len(list) == 0 || bytes.Equal(data, c.sentControls) || len(data) > wire.MaxToClient/2 {
		return nil
	}
	c.sentControls = data
	return w.JSON(api.Message{Event: api.ControlChanged, Data: data})
}
