package host

import (
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/protocol/proof"
)

// screenUser is a connection that shows the screen: a conn of the owner, or a guestConn of a member of an organization.
//
// A guest can do less with it. They only get in with a grant for the screen, which is apart from the ones for projects. They
// cannot take control from somebody else, or do anything on a locked screen, and they do not get the clipboard.
type screenUser interface {
	line() *pipe
	window() *wire.Window
	// userID is how other viewers and the window here know the device.
	userID() string
	event(name, result string) access.Event
	close()
	// may reports whether the device still has the right for an operation. It is asked for each picture.
	may(op string) bool
	isSilent() bool
	// clips is the connection if it can have the clipboard, or nil.
	clips() *conn
	// guest is the connection if it is one of a guest, or nil.
	guest() *guestConn
}

type ownScreen struct{ *conn }

func (c ownScreen) line() *pipe          { return &c.pipe }
func (c ownScreen) window() *wire.Window { return &c.screenWindow }
func (c ownScreen) userID() string       { return c.device }
func (c ownScreen) isSilent() bool       { return c.quiet.isSilent() }
func (c ownScreen) guest() *guestConn    { return nil }
func (c ownScreen) may(op string) bool   { return c.server.cfg.Access.Can(c.device, op) == nil }
func (c ownScreen) clips() *conn {
	if !c.clipKnown {
		return nil
	}
	return c.conn
}

type guestScreen struct{ *guestConn }

func (g guestScreen) line() *pipe          { return &g.pipe }
func (g guestScreen) window() *wire.Window { return &g.screenWindow }
func (g guestScreen) userID() string       { return g.id }
func (g guestScreen) isSilent() bool       { return g.quiet.isSilent() }
func (g guestScreen) guest() *guestConn    { return g.guestConn }
func (g guestScreen) clips() *conn         { return nil }
func (g guestScreen) close()               { g.end() }
func (g guestScreen) may(op string) bool {
	return g.server.cfg.Sharing.Store.Can(g.who(), op) == nil
}

// maxScreenGuests leaves room for the devices of the owner, see maxScreenViewers.
const maxScreenGuests = 3

var (
	errScreenHeld      = &api.Error{Code: api.ScreenNoControl, Message: "Somebody else has control of this screen now. They have to give it up first."}
	errScreenGuestLock = &api.Error{Code: api.ScreenLocked, Message: "The other computer is locked. Its owner has to unlock it first."}
	errScreenRelay     = &api.Error{Code: api.ScreenNoRelay, Message: "The server of the organization does not carry screens, and the two computers have not found a way without it. Both have to be in the same network or VPN for this."}
	errScreenNotShared = &api.Error{Code: api.ScreenGone, Message: "The owner is not sharing the screen now."}
)

// guestMayOpen returns why a guest cannot open the screen now, or nil.
func (x *screens) guestMayOpen(c screenUser) error {
	if c.guest() != nil && x.system.Status(x.ctx).Locked {
		return errScreenGuestLock
	}
	return nil
}

// mayStart reports whether someone can open the screen while the user of this computer does not share it. A guest who can only
// watch cannot: they see what the user shares, for as long as that lasts.
func mayStart(c screenUser) bool { return c.guest() == nil || c.may(api.ScreenControl) }

// hostShares reports whether the user of this computer shares something now.
func (x *screens) hostShares() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.share != nil && x.share.byHost
}

// guestsDone takes back the grants of those who can only watch, because the user has stopped sharing. The next time, they
// choose again who sees it.
func (x *screens) guestsDone() {
	if x.server.cfg.Sharing == nil {
		return
	}
	if err := x.server.cfg.Sharing.Store.TakeScreen(func(g access.ScreenGrant) bool { return !g.Control }); err != nil {
		log.Printf("cannot save that the screen is not shared anymore: %v", err) // it counts already, and also after a restart
	}
	x.server.GuestsChanged()
}

func isGuest(v *screenViewer) bool { return v != nil && v.conn.guest() != nil }

// ownersWatch reports whether a device of the owner is among those who watch. Only for them does the screen stay awake: a guest
// who has left the window open must not keep this computer from locking itself.
func (s *share) ownersWatch() bool {
	return slices.ContainsFunc(s.viewers, func(v *screenViewer) bool { return !isGuest(v) })
}

// shownAs is what one viewer learns about another. A guest does not learn which computers the owner has, nor who a guest of
// another organization is.
func (x *screens) shownAs(you, o *screenViewer) api.ScreenViewer {
	out := api.ScreenViewer{ID: o.conn.userID(), You: o == you}
	to, of := you.conn.guest(), o.conn.guest()
	switch {
	case of == nil && to == nil:
		out.Person = apiPerson(x.server.identify(out.ID))
		if d, ok := x.server.cfg.Access.Device(out.ID); ok {
			out.Device = access.CleanName(d.Name)
		}
	case of == nil:
		out.ID, out.Person = "owner-"+proof.Hash(to.id + "\x00" + out.ID)[:orgTag], api.Person{ID: api.OwnerID}
	default:
		out.Person, out.Device = apiPerson(of.person()), of.computer
		if to != nil && !to.sameOrg(of) {
			_, out.Person = to.mask("", out.Person)
			out.ID, out.Device = "other-"+proof.Hash(to.id + "\x00" + out.ID)[:orgTag], ""
		}
	}
	return out
}

// guestLocked takes control from a guest when the screen is locked, and lets go of what they hold down.
func (x *screens) guestLocked(s *share) {
	x.mu.Lock()
	v := s.holder
	x.mu.Unlock()
	if isGuest(v) {
		x.loseControl(v.conn, x.here("screen-control", "ok: the screen was locked"))
	}
}

// checkScreen is called when the rights of a guest may have changed. Without the one to watch, the connection ends.
func (g *guestConn) checkScreen() bool {
	watch, control := g.server.cfg.Sharing.Store.ScreenOf(g.who())
	x := g.server.screens
	if !watch || x == nil || !control && !x.hostShares() {
		return false
	}
	if !control {
		x.loseControl(guestScreen{g}, x.here("screen-control", "ok: not allowed anymore"))
	}
	return true
}

// offer is what a guest may do with the screen now.
func (g *guestConn) offer() api.ScreenOffer {
	if g.server.screens == nil {
		return api.ScreenOffer{}
	}
	watch, control := g.server.cfg.Sharing.Store.ScreenOf(g.who())
	return api.ScreenOffer{Watch: watch && (control || g.server.screens.hostShares()), Control: control}
}

// overRelay reports whether the pictures would go through a relay that does not want them.
func (s *Server) relayRefuses(p access.Guest) bool {
	return s.cfg.Sharing != nil && s.cfg.Sharing.NoScreens != nil && s.cfg.Sharing.NoScreens(place(p))
}

func (g *guestConn) screenOpen(struct{}) (any, error) {
	x := g.server.screens
	if x == nil {
		return nil, errScreenUnsupported
	}
	if g.relayed && g.from == nil && g.server.relayRefuses(g.guest) {
		return nil, errScreenRelay
	}
	state, err := x.open(guestScreen{g})
	if err != nil {
		if e := (*api.Error)(nil); !errors.As(err, &e) {
			log.Printf("a guest cannot open the screen: %v", err)
			err = &api.Error{Code: api.Failed, Message: "The screen cannot be shown now."} // the text could say more
		}
		return nil, err
	}
	return state, nil
}

// inTime reports whether something that a guest does with the mouse and keyboard has not taken too long.
func (g *guestConn) inTime(req api.Request) bool {
	age := time.Since(time.UnixMilli(req.At))
	return age <= staleAfter && age >= -staleAfter
}

// onScreen are the operations of guests on a connection that is only for the screen.
func onScreen(run func(x *screens, c guestScreen, req api.Request) error) func(*guestConn, api.Request) (any, error) {
	return func(g *guestConn, req api.Request) (any, error) {
		if g.server.screens == nil {
			return nil, errScreenUnsupported
		}
		return struct{}{}, run(g.server.screens, guestScreen{g}, req)
	}
}

func argsOf[A any](req api.Request) (a A, err error) { return a, wire.Decode(req.Args, &a) }

var guestScreenOps = map[string]func(*guestConn, api.Request) (any, error){
	api.ScreenOpen: later(withGuest((*guestConn).screenOpen)),
	api.ScreenClose: onScreen(func(x *screens, c guestScreen, _ api.Request) error {
		x.leave(c)
		return nil
	}),
	api.ScreenAck: onScreen(func(x *screens, c guestScreen, req api.Request) error {
		if a, err := argsOf[api.AckArgs](req); err != nil || !x.arrived(c, a.Bytes) {
			c.end()
		}
		return nil
	}),
	api.ScreenPointer: onScreen(func(x *screens, c guestScreen, req api.Request) error {
		a, err := argsOf[api.ScreenPointerArgs](req)
		if err == nil {
			x.point(c, a)
		}
		return err
	}),
	api.ScreenControl: onScreen(func(x *screens, c guestScreen, req api.Request) error {
		a, err := argsOf[api.ScreenControlArgs](req)
		if err != nil {
			return err
		}
		if a.Take && !c.inTime(req) {
			return errStale
		}
		return x.control(c, a.Take)
	}),
	api.ScreenInput: onScreen(func(x *screens, c guestScreen, req api.Request) error {
		a, err := argsOf[api.ScreenInputArgs](req)
		if err != nil {
			return err
		}
		if len(a.Inputs) > api.MaxScreenInputs {
			c.end()
			return errScreenNoControl
		}
		if !c.inTime(req) {
			x.tooLate(c) // it may have been letting go of a key
			return errStale
		}
		return x.typed(c, a.Inputs)
	}),
}

// viewerName is who watches, for the window and the log here.
func viewerName(e access.Event) string {
	if e.Guest == nil {
		return e.Device
	}
	name, _, _ := strings.Cut(e.Person, " <")
	return name
}
