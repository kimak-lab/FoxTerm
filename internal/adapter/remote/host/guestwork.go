package host

import (
	"bytes"
	"errors"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// What guests can do besides watching: write in the shared drafts, and with access.Full type in the terminals, open, and close
// them. Package sessions decides who has control of a terminal, as between all persons: the owner can always take it.

func (g *guestConn) drafter(op string) drafter {
	return drafter{&g.pipe, g.drafts, apiPerson(g.person()), g.seat(), g.event("", "ok"), g.may(op), g.cutOff}
}

// cutOff is the one of conn.
func (g *guestConn) cutOff(op, why string) (any, error) {
	g.server.log(g.event("request "+op, "disconnected: "+why))
	g.end()
	return nil, errAnswerLater
}

// later runs an operation that takes a while beside the others.
func later(run func(*guestConn, api.Request) (any, error)) func(*guestConn, api.Request) (any, error) {
	return func(g *guestConn, req api.Request) (any, error) {
		select {
		case g.running <- struct{}{}:
		default:
			return nil, &api.Error{Code: api.Busy, Message: "Too much is going on. Try again in a moment."}
		}
		g.server.work.Go(func() {
			defer func() { <-g.running }()
			result, err := run(g, req)
			g.answer(req.ID, result, err)
		})
		return nil, errAnswerLater
	}
}

// answer is the one of pipe, without the name of somebody of another organization.
func (g *guestConn) answer(id uint64, result any, err error) {
	if held, ok := errors.AsType[*sessions.HeldError](err); ok {
		if _, p := g.mask("", apiPerson(held.By)); p.Name != held.By.Name {
			err = errors.New(held.Named(p.Name))
		}
	}
	g.pipe.answer(id, result, err)
}

// typeIn returns a terminal that the guest watches and may type in now.
func (g *guestConn) typeIn(op string, number uint32) (*guestWatch, error) {
	g.mu.Lock()
	w := g.watches[number]
	g.mu.Unlock()
	if w == nil {
		return nil, errNotWatched
	}
	if p, ok := projectOf(g.server.cfg.Manager.Projects(), w.terminal); !ok || !g.allows(op, p) {
		return nil, access.ErrNoRight
	}
	return w, nil
}

func (g *guestConn) input(a api.InputArgs) (any, error) {
	w, err := g.typeIn("input", a.Watch)
	if err != nil {
		return nil, err
	}
	if err := g.server.cfg.Manager.InputFrom(w.terminal, g.seat(), w.viewer.ID(), a.Data, a.ConfirmID); err != nil {
		return nil, err
	}
	if session.Typed(a.Data) {
		g.typist.typed(w.terminal, g.server.presenceChanged)
	}
	return struct{}{}, nil
}

func (g *guestConn) resize(a api.SizeArgs) (any, error) {
	w, err := g.typeIn("resize", a.Watch)
	if err != nil {
		return nil, err
	}
	return g.server.cfg.Manager.Resize(w.terminal, w.viewer.ID(), a.Cols, a.Rows)
}

func (g *guestConn) takeControl(a api.OfWatch) (any, error) {
	w, err := g.typeIn("take-control", a.Watch)
	if err != nil {
		return nil, err
	}
	return struct{}{}, g.server.cfg.Manager.TakeControl(w.terminal, w.viewer.ID())
}

func (g *guestConn) askControl(a api.OfWatch) (any, error) {
	w, err := g.typeIn(api.ControlAsk, a.Watch)
	if err != nil {
		return nil, err
	}
	return struct{}{}, g.server.cfg.Manager.AskControl(w.terminal, w.viewer.ID())
}

func (g *guestConn) answerControl(a api.ControlAnswerArgs) (any, error) {
	w, err := g.typeIn(api.ControlAnswer, a.Watch)
	if err != nil {
		return nil, err
	}
	return struct{}{}, g.server.cfg.Manager.AnswerControl(w.terminal, g.seat(), a.Request, a.Give)
}

// change does something to a terminal that the guest may do it to, and logs it.
func (g *guestConn) change(op, terminal string, do func(*sessions.Manager) error) error {
	p, ok := projectOf(g.server.cfg.Manager.Projects(), terminal)
	if !ok || !g.allows(op, p) {
		return errNotHere
	}
	e := g.eventIn(op, p)
	for _, t := range p.Terminals {
		if t.ID == terminal {
			e.Terminal = t.Name
		}
	}
	err := do(g.server.cfg.Manager)
	if err != nil {
		e.Result = "failed" // the error can repeat what the guest sent
	}
	if err == nil || g.server.spendBudget("guest-failed", g.id) {
		g.server.log(e)
	}
	return err
}

func (g *guestConn) confirm(a api.ConfirmArgs) (any, error) {
	return struct{}{}, g.change("confirm", a.Terminal, func(m *sessions.Manager) error {
		return m.AnswerFrom(a.Terminal, g.seat(), a.ConfirmID, session.Answer{OK: a.OK, Shown: a.Shown, Empty: a.Empty})
	})
}

func (g *guestConn) start(a api.StartArgs) (any, error) {
	for _, p := range g.server.cfg.Manager.Projects() {
		if p.ID != a.ProjectID || !g.allows("start", p) {
			continue
		}
		e := g.eventIn("start", p)
		i, err := g.server.cfg.Manager.Start(session.StartOptions{ProjectID: p.ID, Kind: a.Kind, Name: a.Name, Model: a.Model, PermissionMode: a.PermissionMode})
		if e.Terminal = i.Name; err != nil {
			e.Result = "failed"
		}
		if err == nil || g.server.spendBudget("guest-failed", g.id) {
			g.server.log(e)
		}
		return sharedTerminal(p, i, access.Full), err
	}
	return nil, &api.Error{Code: api.NotFound, Message: "This project does not exist, or it is not shared with you."}
}

func (g *guestConn) reopen(a api.OfTerminal) (any, error) {
	var out api.SharedTerminal
	err := g.change("open", a.Terminal, func(m *sessions.Manager) error {
		i, err := m.Open(a.Terminal)
		out = sharedTerminal(session.Project{ID: i.ProjectID, Name: i.Project}, i, access.Full)
		return err
	})
	return out, err
}

func (g *guestConn) remove(a api.OfTerminal) (any, error) {
	return struct{}{}, g.change("remove", a.Terminal, func(m *sessions.Manager) error { return m.Remove(a.Terminal) })
}

// tellNews is not waited for: this can be the goroutine that reads another connection. It ends with g.
func (g *guestConn) tellNews(news api.News) {
	_, news.By = g.mask("", news.By)
	message := api.Message{Event: api.ControlNews, Data: marshal(news)}
	go g.send(g.first, func(w *wire.Writer) error { return w.JSON(message) })
}

// sendControls and sendDrafts are the ones of conn.
func (g *guestConn) sendControls() { g.sendEach(g.controls, 0, &g.controlled, g.writeControls) }
func (g *guestConn) sendDrafts() {
	g.sendEach(g.drafts.wake, draftEvery, &g.draftsQueued, g.writeDrafts)
}

// sendEach sends what is true when it is written, after every change. At most one is on its way to the writer. g.mu is for
// queued, which write sets back.
func (g *guestConn) sendEach(news <-chan struct{}, every time.Duration, queued *bool, write func(*wire.Writer) error) {
	for {
		select {
		case <-news:
		case <-g.done:
			return
		}
		g.mu.Lock()
		send := !*queued
		*queued = true
		g.mu.Unlock()
		if !send {
			continue
		}
		if !g.send(g.first, write) {
			return
		}
		select {
		case <-time.After(every):
		case <-g.done:
			return
		}
	}
}

func (g *guestConn) writeControls(w *wire.Writer) error {
	g.mu.Lock()
	g.controlled = false
	subscribed := g.subscribed
	g.mu.Unlock()
	if !subscribed {
		return nil
	}
	list := g.server.controlsFor(g.may("input"), g.person())
	for i := range list {
		_, list[i].Holder = g.mask("", list[i].Holder)
		_, list[i].Asker = g.mask("", list[i].Asker)
	}
	data := marshal(api.Controls{Terminals: list})
	if g.sentControls == nil && len(list) == 0 || bytes.Equal(data, g.sentControls) || len(data) > wire.MaxToClient/2 {
		return nil
	}
	g.sentControls = data
	return w.JSON(api.Message{Event: api.ControlChanged, Data: data})
}

func (g *guestConn) writeDrafts(w *wire.Writer) error {
	g.mu.Lock()
	g.draftsQueued = false
	g.mu.Unlock()
	for _, one := range g.server.drafts.collect(g.drafts, g.may(api.DraftOpen)) {
		if err := w.JSON(api.Message{Event: api.DraftChanged, Data: marshal(one)}); err != nil {
			return err
		}
	}
	return nil
}
