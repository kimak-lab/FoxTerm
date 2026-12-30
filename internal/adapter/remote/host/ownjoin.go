package host

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"slices"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
)

// A computer of the owner gets into the list of devices by itself: it comes through the relay with the certificate of an
// organization, which has to be for the same member as the one of this computer. Neither the relay nor what a server says
// besides its certificates counts. Whoever has the account of the owner, or the key of the organization, can get in this way,
// so the owner is told about each new one, can remove it for good, and can turn this off.
//
// From then on it is like any other device: it connects with its own key, see owndirect.go, also in the same network.

var (
	errOwnRefused = &api.Error{Code: api.OwnRefused, Message: "The other computer does not take this one for one of yours. Both have to be signed in to the organization with the same account, and Over the internet has to be on there, in Settings > Remote access."}
	errOwnBlocked = &api.Error{Code: api.OwnBlocked, Message: "This computer was removed on the other one. To let it in again, choose Allow again there, in Settings > Remote access."}
	errOwnOften   = &api.Error{Code: api.Failed, Message: "Too many computers were added on the other one. Try again in a minute."}
)

// joinOwn answers the only request of such a connection.
func (s *Server) joinOwn(tls *wire.Conn, k known) {
	kind, body, err := wire.NewReader(tls, wire.MaxToHost).Next()
	var req api.Request
	if err != nil || kind != wire.JSON || json.Unmarshal(body, &req) != nil {
		return
	}
	out := api.Message{ID: req.ID}
	joined, err := s.joined(tls, k, req)
	if err != nil {
		var e *api.Error
		if !errors.As(err, &e) {
			e = &api.Error{Code: api.Failed, Message: err.Error()}
		}
		out.Error = e
	} else {
		out.Result = marshal(joined)
	}
	_ = tls.SetDeadline(time.Now().Add(refusedTimeout))
	if wire.NewWriter(tls, wire.MaxToClient).JSON(out) == nil && tls.CloseWrite() == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(tls, wire.MaxToHost)) // otherwise the end could overtake the answer
	}
}

func (s *Server) joined(tls *wire.Conn, k known, req api.Request) (out api.OwnJoined, err error) {
	v := k.visitor
	e := access.Event{Event: "own-join", Address: relayed, DeviceID: v.Device}
	refuse := func(err *api.Error) (api.OwnJoined, error) {
		if s.spendBudget("own-refused", v.Account+" "+v.Org) { // all of an organization together, so that nobody fills the log
			e.Result = "refused: " + string(err.Code)
			s.cfg.Access.Log.Add(e)
		}
		return api.OwnJoined{}, err
	}
	var a api.OwnJoinArgs
	if k.why != nil || req.Op != api.OwnJoin || !s.isOwn(v) || wire.Decode(req.Args, &a) != nil {
		return refuse(errOwnRefused)
	}
	key := ed25519.PublicKey(a.Key)
	if tls.Vouched(key, wire.ClientSide, a.Proof) != nil {
		return refuse(errOwnRefused)
	}
	before := s.cfg.Access.Devices()
	id := access.DeviceID(key)
	if !slices.ContainsFunc(before, func(d access.Device) bool { return d.ID == id }) && !s.spendBudget("own-new", v.Account+" "+v.Org) {
		return out, errOwnOften // each one is written, and the owner is told about it
	}
	out.Key = s.cfg.Access.Key().Public().(ed25519.PublicKey)
	if out.Proof, err = tls.Vouch(s.cfg.Access.Key(), wire.HostSide); err != nil {
		return out, err
	}
	d, fresh, err := s.cfg.Access.AddOwn(key, a.Name, access.Via{Guest: v.Guest, Device: v.Device})
	e.DeviceID, e.Device = id, access.CleanName(a.Name)
	if errors.Is(err, devices.ErrBlocked) {
		return refuse(errOwnBlocked)
	} else if errors.Is(err, devices.ErrTooMany) {
		return out, err
	} else if err != nil {
		log.Printf("cannot add a computer of the owner: %v", err)
		return out, errors.New("The other computer could not save this. It may have no space left.")
	}
	_ = s.revoke(func() error { return nil }) // for agents on what it was before, with another key
	s.dropRemoved(before)
	// It can have been taken from the organization a moment ago, or the owner has turned this off.
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if fresh && (closed || !s.isOwn(v)) {
		s.cfg.Access.Expel(func(o access.Via) bool { return o == *d.Via })
	}
	s.expel()
	if _, ok := s.cfg.Access.Device(d.ID); !ok {
		return refuse(errOwnRefused)
	}
	if !fresh {
		return out, nil
	}
	e.Result, e.Device, e.Person = "ok", d.Name, string(d.Role)
	s.cfg.Access.Log.Add(e)
	s.cfg.OnChange()
	if s.cfg.Sharing.OnOwn != nil {
		s.cfg.Sharing.OnOwn(d)
	}
	return out, nil
}

// isOwn reports whether a certificate is for another computer of the same member as this one, where that is allowed.
func (s *Server) isOwn(v guests.Visitor) bool {
	if v.Member == "" || !s.ownAllowed(place(v.Guest)) {
		return false
	}
	_, der, err := s.cfg.Sharing.Cert(v.Org)
	if err != nil {
		return false
	}
	x, err := x509.ParseCertificate(der)
	if err != nil {
		return false
	}
	mine, err := s.cfg.Sharing.Store.Identify(v.Org, []*x509.Certificate{x}, cert.Host)
	return err == nil && mine.Guest == v.Guest && mine.Device != v.Device
}

// expel removes the computers that got in by themselves and that the organization does not list anymore, or that belong to an
// organization that this computer has left.
func (s *Server) expel() {
	if s.cfg.Sharing == nil {
		return
	}
	gone := s.cfg.Sharing.Store.Gone
	if !slices.ContainsFunc(s.cfg.Access.Devices(), func(d access.Device) bool { return d.Via != nil && gone(*d.Via) }) {
		return
	}
	var out []access.Device
	_ = s.revoke(func() error { out = s.cfg.Access.Expel(gone); return nil }) // also what its agents wait for
	for _, d := range out {
		s.drop(func(c *conn) bool { return c.device == d.ID })
		s.cfg.Access.Log.Add(access.Event{Event: "remove-device", Result: "ok: by the organization", Person: string(d.Role), Device: d.Name, DeviceID: d.ID})
	}
	if len(out) > 0 {
		s.cfg.OnChange()
	}
}

// AllowAgain lets a computer that was removed get in by itself again.
func (w *Switch) AllowAgain(id string) error {
	store, err := w.open(false)
	if err != nil || store == nil {
		return err
	}
	if err := store.Unblock(id); err != nil {
		return err
	}
	w.cfg.OnChange()
	return nil
}

// nearby says where the device can reach this computer without a relay.
func (c *conn) nearby(struct{}) (any, error) {
	out := api.NearbyPlaces{Addresses: []string{}, Port: c.server.cfg.Port}
	if c.server.cfg.Addrs == nil || out.Port == 0 {
		return out, nil
	}
	addrs, err := c.server.cfg.Addrs()
	if err != nil {
		return out, nil // it only takes longer then
	}
	out.Addresses = access.Reachable(addrs, maxNearby)
	return out, nil
}

// maxNearby is more than a computer has, also with containers.
const maxNearby = 16
