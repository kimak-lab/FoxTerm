package screen

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"foxterm/internal/domain/screen"
)

const (
	portalName       = "org.freedesktop.portal.Desktop"
	portalPath       = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	remoteDesktop    = "org.freedesktop.portal.RemoteDesktop"
	screenCast       = "org.freedesktop.portal.ScreenCast"
	requestInterface = "org.freedesktop.portal.Request"
	sessionInterface = "org.freedesktop.portal.Session"

	// The bits of the portal.
	devices        = uint32(1 | 2) // keyboard and pointer
	sourceMonitor  = uint32(1)
	sourceWindow   = uint32(2)
	cursorEmbedded = uint32(2)
	persistForever = uint32(2)
)

var (
	// prepareTimeout is for the steps before the dialog could appear, and the portal may have to be started.
	prepareTimeout = 15 * time.Second
	// silentTimeout is for opening without a dialog, which takes less than a tenth of a second. If the
	// portal does not accept the token, it shows the dialog instead, and that must be gone soon. A desktop
	// that is only slow then, such as after it has woken up, would lose the token.
	silentTimeout = 8 * time.Second
)

// errToken means that the portal has opened nothing for a token, and that the token is used up.
var errToken = errors.New("the portal does not accept the token")

var errPortal = errors.New("the portal refused")

type options = map[string]dbus.Variant

// portal is a session of the portal, with the connection it belongs to: it ends with that.
type portal struct {
	conn   *dbus.Conn
	handle dbus.ObjectPath
	// closed is closed once the system has ended the session.
	closed chan struct{}

	stream  uint32     // the PipeWire node
	mapping string     // see region
	x, y    int32      // of the stream among the screens
	control bool       // the user has allowed input
	clip    *clipboard // nil if the user has not allowed it
}

// openPortal opens a session. token is empty for one that the user is asked about. The new token is
// empty if the user does not want the choice to be kept. clip asks for the clipboard too.
func openPortal(ctx context.Context, conn *dbus.Conn, source uint32, token string, keep, clip bool) (_ *portal, next string, err error) {
	p := &portal{conn: conn, closed: make(chan struct{})}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	prepare, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	r, err := p.request(prepare, remoteDesktop+".CreateSession", options{"session_handle_token": dbus.MakeVariant(handleToken())})
	if err != nil {
		return nil, "", err
	}
	handle, _ := r["session_handle"].Value().(string) // a string, not a path, by mistake of the portal
	if p.handle = dbus.ObjectPath(handle); !p.handle.IsValid() {
		return nil, "", errors.New("the portal gave no session")
	}
	if err := p.watch(); err != nil {
		return nil, "", err
	}
	if token != "" {
		// The portal uses up the token as soon as it has it. So from here on, this goes on without the
		// caller, or the next token would be lost.
		ctx = context.WithoutCancel(ctx)
		var cancel context.CancelFunc
		prepare, cancel = context.WithTimeout(ctx, prepareTimeout)
		defer cancel()
	}
	choice := options{"types": dbus.MakeVariant(devices)}
	if keep {
		choice["persist_mode"] = dbus.MakeVariant(persistForever)
	}
	if token != "" {
		choice["restore_token"] = dbus.MakeVariant(token)
	}
	if _, err := p.request(prepare, remoteDesktop+".SelectDevices", p.handle, choice); err != nil {
		return nil, "", err
	}
	if _, err := p.request(prepare, screenCast+".SelectSources", p.handle, options{
		"types": dbus.MakeVariant(source), "multiple": dbus.MakeVariant(false), "cursor_mode": dbus.MakeVariant(cursorEmbedded),
	}); err != nil {
		return nil, "", err
	}

	var board *clipboard
	if clip {
		board = p.askClipboard(prepare)
	}

	start := ctx
	if token != "" {
		var cancel context.CancelFunc
		start, cancel = context.WithTimeout(ctx, silentTimeout)
		defer cancel()
	}
	if r, err = p.request(start, remoteDesktop+".Start", p.handle, "", options{}); err != nil {
		if token != "" && (errors.Is(err, screen.ErrRefused) || errors.Is(err, errPortal) || errors.Is(err, context.DeadlineExceeded)) {
			err = fmt.Errorf("%w: %w", errToken, err)
		}
		return nil, "", err
	}
	next, _ = r["restore_token"].Value().(string)
	granted, _ := r["devices"].Value().(uint32)
	p.control = granted&devices == devices
	if on, _ := r["clipboard_enabled"].Value().(bool); on {
		p.clip = board
	}
	var streams []struct {
		Node  uint32
		Props options
	}
	// If what a token stands for is gone, such as a screen that is not connected anymore, GNOME answers
	// without a stream, and does not call that an error.
	if v, ok := r["streams"]; ok {
		if err := v.Store(&streams); err != nil {
			return nil, "", err
		}
	}
	if len(streams) == 0 {
		return nil, "", fmt.Errorf("%w: there is no stream", errToken)
	}
	p.stream = streams[0].Node
	p.mapping, _ = streams[0].Props["mapping_id"].Value().(string)
	var at struct{ X, Y int32 }
	if v, ok := streams[0].Props["position"]; ok && v.Store(&at) == nil {
		p.x, p.y = at.X, at.Y
	}
	return p, next, nil
}

func handleToken() string { return "foxterm" + rand.Text() }

// request calls a method of the portal that is answered with a signal. If ctx ends first, the portal is
// told to close the dialog.
func (p *portal) request(ctx context.Context, method string, args ...any) (options, error) {
	token := handleToken()
	args[len(args)-1].(options)["handle_token"] = dbus.MakeVariant(token)
	sender := strings.ReplaceAll(strings.TrimPrefix(p.conn.Names()[0], ":"), ".", "_")
	want := dbus.ObjectPath(string(portalPath) + "/request/" + sender + "/" + token)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(want), dbus.WithMatchInterface(requestInterface)}
	if err := p.conn.AddMatchSignalContext(ctx, match...); err != nil {
		return nil, err
	}
	defer func() { _ = p.conn.RemoveMatchSignal(match...) }()
	signals := make(chan *dbus.Signal, 16)
	p.conn.Signal(signals)
	defer p.conn.RemoveSignal(signals)
	var handle dbus.ObjectPath
	if err := p.conn.Object(portalName, portalPath).CallWithContext(ctx, method, 0, args...).Store(&handle); err != nil {
		p.conn.Object(portalName, want).Call(requestInterface+".Close", dbus.FlagNoReplyExpected)
		return nil, err
	}
	for {
		select {
		case sig, ok := <-signals:
			if !ok {
				return nil, errors.New("the connection to the desktop has ended")
			}
			if sig.Path != want || sig.Name != requestInterface+".Response" {
				continue
			}
			var code uint32
			var result options
			if err := dbus.Store(sig.Body, &code, &result); err != nil {
				return nil, err
			}
			switch code {
			case 0:
				return result, nil
			case 1:
				return nil, screen.ErrRefused
			}
			return nil, fmt.Errorf("%w %s", errPortal, method[strings.LastIndex(method, ".")+1:])
		case <-ctx.Done():
			p.conn.Object(portalName, want).Call(requestInterface+".Close", dbus.FlagNoReplyExpected)
			return nil, ctx.Err()
		}
	}
}

// watch closes closed when the system ends the session.
func (p *portal) watch() error {
	if err := p.conn.AddMatchSignal(dbus.WithMatchObjectPath(p.handle), dbus.WithMatchInterface(sessionInterface)); err != nil {
		return err
	}
	signals := make(chan *dbus.Signal, 16)
	p.conn.Signal(signals)
	go func() {
		// The channel is closed with the connection.
		for sig := range signals {
			if sig.Path == p.handle && sig.Name == sessionInterface+".Closed" {
				break
			}
		}
		close(p.closed)
		for range signals {
		}
	}()
	return nil
}

// pipeWire returns a connection to PipeWire that only has the stream of the session.
func (p *portal) pipeWire(ctx context.Context) (*os.File, error) {
	return p.file(ctx, screenCast+".OpenPipeWireRemote", "pipewire")
}

// eis returns a connection for input, see ei.
func (p *portal) eis(ctx context.Context) (*os.File, error) {
	return p.file(ctx, remoteDesktop+".ConnectToEIS", "eis")
}

func (p *portal) file(ctx context.Context, method, name string) (*os.File, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var fd dbus.UnixFD
	if err := p.conn.Object(portalName, portalPath).CallWithContext(ctx, method, 0, p.handle, options{}).Store(&fd); err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (p *portal) close() {
	if p.handle != "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		p.conn.Object(portalName, p.handle).CallWithContext(ctx, sessionInterface+".Close", 0)
		cancel()
	}
	p.conn.Close()
}
