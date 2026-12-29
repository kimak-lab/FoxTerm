package client

import (
	"context"
	"errors"
	"slices"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
)

// errNoScreen comes when somebody else does not share their screen anymore.
var errNoScreen = &Error{Permanent: true, Message: "This screen is not shared with you anymore."}

type openScreen func(*wire.Conn, wire.Hello) (l *link, end func())

// asGuest makes the connection for the screen of somebody else's computer. That is another connection of a guest, which proves
// again who both are, and leaves the relay if it can.
func (v *screenViewer) asGuest(ctx context.Context, cfg Config, open openScreen) (*link, func(), error) {
	g := cfg.guest
	hello := api.Hello(cfg.App)
	hello.Features = append(hello.Features, api.FeatureScreenOnly)
	hello.Name = g.of.cfg.Name
	first, err := g.connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	theirs, err := greet(withHello(ctx, hello), first.conn, cfg.App)
	if err != nil {
		return nil, nil, err
	}
	asking, cancel := context.WithCancel(ctx)
	// The connection for the terminals shows the code if there is one to compare, and this one starts again after that.
	if _, err = g.approval(asking, first.conn, true, func(*Checking) { cancel() }); err == nil && first.relayed && !g.of.compared(g.host.pin()) {
		err = errLost
	}
	cancel()
	if err != nil {
		first.conn.NetConn().Close()
		return nil, nil, err
	}
	l, end := open(first.conn, theirs)
	if err := l.ping(ctx); err != nil {
		err = l.reason(err)
		end()
		return nil, nil, err
	}
	if first.relayed && slices.Contains(l.features, api.FeatureDirect) {
		if d, err := v.client.withoutRelay(ctx, cfg, l, hello); err == nil {
			return v.beside(ctx, l, end, d, open, g)
		}
	}
	go g.keep(l, first.who, false)
	return l, end, nil
}

// beside goes on with the connection without the relay. The other one stays open, and both end together.
func (v *screenViewer) beside(ctx context.Context, relay *link, endRelay func(), d directly, open openScreen, g *asGuest) (*link, func(), error) {
	go relay.keepAlive()
	l, end := open(d.conn, d.hello)
	go func() {
		select {
		case <-relay.done:
			l.close(errLost)
		case <-l.done:
		}
	}()
	go g.keep(l, d.who, true)
	return l, func() {
		if !l.running() && ctx.Err() == nil {
			select {
			case <-relay.done:
			case <-time.After(time.Second):
				v.client.stayOnRelay()
			}
		}
		end()
		endRelay()
	}, nil
}

// toldBy makes an error of the host safe to show. What somebody else's computer says could be anything.
func (v *screenViewer) toldBy(err error) error {
	e, ok := errors.AsType[*api.Error](err)
	if !ok || v.client.cfg.guest == nil {
		return err
	}
	text := map[api.Code]string{
		api.ScreenStopped:   "Sharing the screen was stopped on the other computer. Its owner has to allow it there again.",
		api.ScreenNotSetUp:  "The owner has not set up sharing the screen yet. They do that in Settings > Remote access.",
		api.ScreenLocked:    "The other computer is locked. Its owner has to unlock it first.",
		api.ScreenFull:      "Too many people watch this screen already.",
		api.ScreenGone:      "The screen is not shared anymore.",
		api.ScreenNoRelay:   "The server of the organization does not carry screens, and the two computers have not found a way without it. Both have to be in the same network or VPN for this.",
		api.ScreenNoControl: "Somebody else has control of this screen now. They have to give it up first.",
		api.NoRight:         errNoScreen.Message,
		api.NotShared:       errNoScreen.Message,
	}[e.Code]
	if text == "" {
		text = access.CleanName(e.Message)
	}
	return &api.Error{Code: e.Code, Message: text}
}
