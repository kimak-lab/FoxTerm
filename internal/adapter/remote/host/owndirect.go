package host

import (
	"context"
	"crypto/ed25519"
	"net"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/guests"
)

// A computer of the owner can come through the relay of an organization too. The relay only carries the connection: the device
// has to be in the list here already, which it got into in the same network, and it has the same rights as there. The
// organization has no say in that, so its certificates mean nothing here.

// ownAllowed reports whether the owner's computers may come through the relay of an organization now.
func (s *Server) ownAllowed(p guests.Place) bool {
	return s.cfg.Sharing != nil && s.cfg.Sharing.Store.Own(p)
}

// acceptOwn takes only devices that are approved already: nobody can ask for that over the internet.
func (s *Server) acceptOwn(p guests.Place) wire.Accept {
	return func(peer ed25519.PublicKey) error {
		if _, ok := s.cfg.Access.Device(access.DeviceID(peer)); !ok || !s.ownAllowed(p) {
			return access.ErrUnknownDevice
		}
		return nil
	}
}

// ownMayDig reports whether a connection of the owner's computer can be replaced by one without the relay.
func (s *Server) ownMayDig(p guests.Place) bool {
	return s.cfg.Sharing != nil && s.cfg.Sharing.Hole != nil && s.cfg.Sharing.Store.Direct(p)
}

// direct opens a port for the same device, which has come through a relay. Unlike the one of a guest, that connection goes on
// without this one: only the list of devices here decides about it.
func (c *conn) direct(req api.Request) {
	var a api.Places
	if wire.Decode(req.Args, &a) != nil || c.relay == nil || c.dug || !c.server.ownMayDig(*c.relay) ||
		c.server.acceptOwn(*c.relay)(c.tls.Peer) != nil || !c.server.spendBudget(api.Direct, c.device) {
		c.answer(req.ID, nil, errNotDirect)
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, digTime)
	mine, accept, err := c.server.cfg.Sharing.Hole(ctx, *c.relay, a.Addresses)
	if err != nil {
		cancel()
		c.answer(req.ID, nil, errNotDirect)
		return
	}
	c.server.work.Go(func() {
		defer cancel()
		if raw, err := accept(ctx); err == nil {
			go c.server.handleDug(raw, c.tls.Peer, *c.relay)
		}
	})
	c.answer(req.ID, api.Places{Addresses: mine}, nil)
}

func (s *Server) handleDug(raw net.Conn, device ed25519.PublicKey, p guests.Place) {
	defer raw.Close()
	s.wait(raw)
	defer s.waited(raw)
	_ = raw.SetDeadline(time.Now().Add(startTimeout))
	tls, err := wire.Server(context.Background(), raw, s.cfg.Access.Key(), func(peer ed25519.PublicKey) error {
		if !device.Equal(peer) {
			return access.ErrUnknownDevice // somebody else has found the port
		}
		return s.acceptOwn(p)(peer)
	})
	if err == nil {
		s.serve(raw, tls, remoteAddress(raw), &p, true)
	}
}

// checkOwn ends the connections that came through a relay where that is not allowed anymore.
func (s *Server) checkOwn() {
	s.drop(func(c *conn) bool {
		_, known := s.cfg.Access.Device(c.device) // it can have been removed before the connection was in the list
		return c.relay != nil && (!known || !s.ownAllowed(*c.relay) || c.dug && !s.ownMayDig(*c.relay))
	})
}
