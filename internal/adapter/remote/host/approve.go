package host

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"slices"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/guests"
)

// A device waits here, before it is a guest, the first time that it comes over the internet, or that its member has full
// access. All it gets is that it waits.

const (
	maxAsking = 5 // of all members together, and one of each
	// refusedFor is how long a member who was refused cannot ask again, with any device.
	refusedFor = 10 * time.Minute
	// tellAgain is how long the owner is not told again about a member who still asks. Their computer asks by itself.
	tellAgain = 12 * time.Hour
)

// These are shorter in tests. approveTime is how long the owner has, and stillEvery how often the device hears that it still
// waits, which also notices that it is gone.
var (
	approveTime = 10 * time.Minute
	stillEvery  = 5 * time.Second
)

// GuestRequest is a device of a member that waits for the owner.
type GuestRequest struct {
	// ID is for ApproveGuest and RefuseGuest, so that they cannot apply to another device.
	ID string `json:"id"`
	access.Guest
	// Name is the one that the owner has seen, and Computer what the device calls itself, which proves nothing.
	Name     string `json:"name"`
	Computer string `json:"computer"`
	// Code must be the same as on the screen of the member.
	Code  string    `json:"code"`
	Since time.Time `json:"since"`
	// Relayed means that it comes over the internet, and Full that whoever uses it can type in the terminals afterwards.
	Relayed bool `json:"relayed"`
	Full    bool `json:"full"`
	// Screen means that they can see the screen afterwards, and Control that they can use the mouse and keyboard.
	Screen  bool `json:"screen"`
	Control bool `json:"control"`
}

type asking struct {
	GuestRequest
	visitor guests.Visitor
	answer  chan error
}

var (
	errGuestRefused = &api.Error{Code: api.EnrollRefused, Message: "You were refused on the other computer."}
	errGuestBusy    = &api.Error{Code: api.EnrollBusy, Message: "Others are asking for approval on the other computer. Try again later."}
	errGuestTime    = &api.Error{Code: api.EnrollClosed, Message: "Nobody has answered on the other computer. Ask for it there, and try again."}
)

// ServeRelayed is for one connection that has come through the relay of an organization: of a guest, or of another computer of
// the owner, see owndirect.go. It returns once the connection has ended, also when ctx does. Then, whoever calls this closes
// raw.
func (s *Server) ServeRelayed(ctx context.Context, raw net.Conn, p guests.Place) {
	s.waitIn(&s.relayWaiting, raw)
	defer raw.Close()
	defer s.waitedIn(&s.relayWaiting, raw)
	if s.cfg.Sharing == nil {
		return
	}
	_ = raw.SetDeadline(time.Now().Add(startTimeout))
	var own wire.Accept
	if s.ownAllowed(p) {
		own = s.acceptOwn(p)
	}
	var k known
	tls, isOwn, err := wire.RelayServer(ctx, raw, s.cfg.Access.Key(), own, s.certs(&k))
	switch {
	case err != nil:
	case isOwn:
		s.waitedIn(&s.relayWaiting, raw)
		s.serve(raw, tls, relayed, &p, false)
	default:
		s.serveGuest(ctx, raw, tls, k, true, nil)
	}
}

// approve returns once a device may go on. It always tells the device whether it has to wait, so that the user there knows
// whether there is a code to compare.
func (s *Server) approve(ctx context.Context, g *guestConn) error {
	w := wire.NewWriter(g.tls, wire.MaxToClient)
	say := func(waiting bool) error {
		_ = g.raw.SetDeadline(time.Now().Add(startTimeout))
		return w.JSON(api.Message{Event: api.Approval, Data: marshal(api.ApprovalState{Waiting: waiting})})
	}
	v := g.who()
	ok, err := s.approved(v, g.relayed)
	if err != nil {
		return err
	}
	if ok {
		return say(false)
	}
	a := &asking{visitor: v, answer: make(chan error, 1), GuestRequest: GuestRequest{ID: rand.Text(), Guest: v.Guest, Name: g.name, Computer: g.computer, Code: g.tls.Code, Since: time.Now(),
		Relayed: g.relayed}}
	a.Full, a.Screen, a.Control = s.cfg.Sharing.Store.Awaits(v)
	news, err := s.ask(a)
	if err != nil {
		return err
	}
	defer s.unask(a)
	if s.spendBudget("guest-ask", v.Member) {
		s.log(g.event("guest-approve", "waiting"))
	}
	s.cfg.OnChange()
	if news && s.cfg.Sharing.OnAsk != nil {
		s.cfg.Sharing.OnAsk(a.GuestRequest)
	}
	over := time.NewTimer(approveTime)
	defer over.Stop()
	still := time.NewTicker(stillEvery)
	defer still.Stop()
	for {
		if err := say(true); err != nil {
			return err
		}
		select {
		case err := <-a.answer:
			if err != nil {
				return err
			}
			return say(false)
		case <-still.C:
		case <-over.C:
			return errGuestTime
		case <-ctx.Done():
			return errGuestTime
		}
		if err := s.mayAsk(v, g.relayed); err != nil { // a share can be over by now
			return err
		}
	}
}

// approved reports whether a device may go on, or why nobody may who comes this way.
func (s *Server) approved(v guests.Visitor, fromRelay bool) (bool, error) {
	if fromRelay {
		return s.cfg.Sharing.Store.MayRelay(v)
	}
	return !s.cfg.Sharing.Store.NeedsApproval(v), nil
}

// mayAsk reports why a device cannot wait for the owner anymore.
func (s *Server) mayAsk(v guests.Visitor, fromRelay bool) error {
	if _, err := s.approved(v, fromRelay); err != nil {
		return err
	}
	return s.cfg.Sharing.Store.Can(v, "projects")
}

// recheckAsking turns away who may not wait anymore, and lets in who does not have to.
func (s *Server) recheckAsking() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asking = slices.DeleteFunc(s.asking, func(a *asking) bool {
		err := s.mayAsk(a.visitor, a.Relayed)
		if err == nil {
			if ok, _ := s.approved(a.visitor, a.Relayed); !ok {
				return false
			}
		}
		a.answer <- err
		return true
	})
}

// ask puts a device in the list. news tells whether its member was not there before.
func (s *Server) ask(a *asking) (news bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, errGuestTime
	}
	if at, ok := s.guestsRefused[a.Guest]; ok && time.Since(at) < refusedFor {
		return false, errGuestRefused
	}
	news = true
	if i := slices.IndexFunc(s.asking, func(o *asking) bool { return o.Guest == a.Guest }); i >= 0 {
		// It has connected again, and its code is another one now.
		if s.asking[i].visitor.Device != a.visitor.Device {
			return false, errGuestBusy
		}
		s.asking[i].answer <- errGuestTime
		s.asking = slices.Delete(s.asking, i, i+1)
		news = false
	}
	if len(s.asking) >= maxAsking {
		return false, errGuestBusy
	}
	if news {
		news = time.Since(s.guestsAsked[a.Guest]) > tellAgain
	}
	if news {
		s.guestsAsked[a.Guest] = time.Now()
	}
	s.asking = append(s.asking, a)
	return news, nil
}

func (s *Server) unask(a *asking) {
	s.mu.Lock()
	s.asking = slices.DeleteFunc(s.asking, func(o *asking) bool { return o == a })
	s.mu.Unlock()
	s.cfg.OnChange()
}

// takeAsking removes a request, so that it is answered once.
func (s *Server) takeAsking(id string) (*asking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.asking, func(o *asking) bool { return o.ID == id })
	if i < 0 {
		return nil, errRequestGone
	}
	a := s.asking[i]
	s.asking = slices.Delete(s.asking, i, i+1)
	return a, nil
}

// ApproveGuest lets a device in, now and later. Only the app window may call this, after the owner has compared the codes.
func (s *Server) ApproveGuest(id string) error {
	a, err := s.takeAsking(id)
	if err != nil {
		return err
	}
	if err := s.mayAsk(a.visitor, a.Relayed); err != nil {
		a.answer <- err
		return errRequestGone
	}
	if err := s.cfg.Sharing.Store.Approve(a.visitor, a.Name, a.Computer); err != nil {
		a.answer <- errGuestTime
		return err
	}
	s.mu.Lock()
	delete(s.guestsAsked, a.Guest) // another device of them is news
	s.mu.Unlock()
	s.logAsking(a, "ok")
	a.answer <- nil
	return nil
}

// RefuseGuest turns a device away. Its member cannot ask again for a while.
func (s *Server) RefuseGuest(id string) error {
	a, err := s.takeAsking(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.guestsRefused[a.Guest] = time.Now()
	s.mu.Unlock()
	s.logAsking(a, "refused")
	a.answer <- errGuestRefused
	return nil
}

func (s *Server) logAsking(a *asking, result string) {
	e := access.Event{Event: "guest-approve", Result: result, Person: a.Name, DeviceID: a.visitor.Device, Guest: &a.Guest, GuestDevice: a.visitor.Device}
	if a.Relayed {
		e.Address = relayed
	}
	s.log(e)
}

func (s *Server) requests() []GuestRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []GuestRequest{}
	for _, a := range s.asking {
		out = append(out, a.GuestRequest)
	}
	return out
}

func approvalError(err error) *api.Error {
	if errors.Is(err, guests.ErrNoInternet) {
		return &api.Error{Code: api.NoInternet, Message: err.Error()}
	}
	return nil
}
