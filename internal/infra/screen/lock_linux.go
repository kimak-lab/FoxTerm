package screen

import (
	"context"
	"errors"
	"sync"

	"github.com/godbus/dbus/v5"

	"foxterm/internal/domain/screen"
)

// screenSaver is an interface that tells whether the screen is locked. The first one that is there is
// used. GNOME has both, and its own one is more direct.
type screenSaver struct {
	name string
	path dbus.ObjectPath
}

var screenSavers = []screenSaver{
	{"org.gnome.ScreenSaver", "/org/gnome/ScreenSaver"},
	{"org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver"},
}

var errNoScreenSaver = errors.New("This desktop does not tell whether the screen is locked.")

// saver returns the interface that this desktop has.
func saver(ctx context.Context, conn *dbus.Conn) (screenSaver, error) {
	for _, v := range screenSavers {
		var there bool
		if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, v.name).Store(&there); err != nil {
			return screenSaver{}, err
		}
		if there {
			return v, nil
		}
	}
	return screenSaver{}, errNoScreenSaver
}

// locked reports whether the screen is locked. A desktop that does not tell counts as not locked: the
// portal refuses to share a locked screen anyway.
func (s *system) locked(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	conn, err := s.bus()
	if err != nil {
		return false, err
	}
	v, err := saver(ctx, conn)
	if err != nil {
		return false, err
	}
	var on bool
	err = conn.Object(v.name, v.path).CallWithContext(ctx, v.name+".GetActive", 0).Store(&on)
	return on, err
}

func (s *system) Lock() error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	conn, err := s.bus()
	if err != nil {
		return err
	}
	v, err := saver(ctx, conn)
	if err != nil {
		return err
	}
	err = conn.Object(v.name, v.path).CallWithContext(ctx, v.name+".Lock", 0).Err
	if errors.Is(err, context.DeadlineExceeded) {
		// GNOME answers only once the curtain has come down.
		if on, _ := s.locked(context.Background()); on {
			return nil
		}
	}
	return err
}

func (s *system) WatchLock(fn func(bool)) (stop func()) {
	conn, err := s.bus()
	if err != nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	for _, v := range screenSavers {
		_ = conn.AddMatchSignal(dbus.WithMatchObjectPath(v.path), dbus.WithMatchInterface(v.name), dbus.WithMatchMember("ActiveChanged"))
	}
	// Known before this returns, so that a change right after it is not missed.
	last, _ := s.locked(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-signals:
				if !ok {
					return
				}
				var on bool
				ours := false
				for _, v := range screenSavers {
					ours = ours || sig.Path == v.path && sig.Name == v.name+".ActiveChanged"
				}
				// GNOME sends both signals.
				if !ours || dbus.Store(sig.Body, &on) != nil || on == last {
					continue
				}
				last = on
				fn(on)
			}
		}
	}()
	return sync.OnceFunc(func() {
		cancel()
		conn.RemoveSignal(signals)
		// Matches are counted by the bus, so others that watch keep theirs.
		for _, v := range screenSavers {
			_ = conn.RemoveMatchSignal(dbus.WithMatchObjectPath(v.path), dbus.WithMatchInterface(v.name), dbus.WithMatchMember("ActiveChanged"))
		}
	})
}

const awakeReason = "Someone watches this screen"

func (s *system) KeepAwake() (release func(), err error) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	conn, err := s.bus()
	if err != nil {
		return nil, err
	}
	// The one of freedesktop.org, which GNOME and KDE have. It ends with the connection.
	o := conn.Object(screenSavers[1].name, screenSavers[1].path)
	var cookie uint32
	if o.CallWithContext(ctx, screenSavers[1].name+".Inhibit", 0, "FoxTerm", awakeReason).Store(&cookie) == nil {
		return sync.OnceFunc(func() { o.Call(screenSavers[1].name+".UnInhibit", dbus.FlagNoReplyExpected, cookie) }), nil
	}
	const idle = uint32(8)
	var handle dbus.ObjectPath
	err = conn.Object(portalName, portalPath).CallWithContext(ctx, "org.freedesktop.portal.Inhibit.Inhibit", 0, "", idle,
		map[string]dbus.Variant{"reason": dbus.MakeVariant(awakeReason)}).Store(&handle)
	if err != nil {
		return nil, err
	}
	return sync.OnceFunc(func() { conn.Object(portalName, handle).Call(requestInterface+".Close", dbus.FlagNoReplyExpected) }), nil
}

// extensionID is of "Allow Locked Remote Desktop", which keeps GNOME from ending remote desktops when
// the screen is locked.
const extensionID = "allowlockedremotedesktop@kamens.us"

func (s *system) extension(ctx context.Context) screen.Extension {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	conn, err := s.bus()
	if err != nil {
		return screen.ExtensionNone
	}
	var info map[string]dbus.Variant
	// The shell itself answers. Without GNOME, nothing has this name, and nothing is started.
	err = conn.Object("org.gnome.Shell", "/org/gnome/Shell").CallWithContext(ctx, "org.gnome.Shell.Extensions.GetExtensionInfo", dbus.FlagNoAutoStart, extensionID).Store(&info)
	if err != nil {
		return screen.ExtensionNone
	}
	state, ok := info["state"].Value().(float64)
	switch {
	case !ok:
		return screen.ExtensionMissing
	case state == 1: // ACTIVE
		return screen.ExtensionOn
	}
	return screen.ExtensionOff
}
