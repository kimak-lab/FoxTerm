// Package screen captures the screen of this computer with the portals of the desktop and GStreamer. Nothing is
// captured, and the system is not asked for anything, until Open is called.
package screen

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"foxterm/internal/domain/screen"
)

const (
	tokenFile = "screen.token"
	// clipboardFile is there if the clipboard was allowed together with the token. The clipboard is not asked
	// for with another token: a portal that does not take it then would use the token up.
	clipboardFile = "screen.clipboard"
	// inspectTimeout is long, because GStreamer looks through all of its plugins the first time.
	inspectTimeout = 20 * time.Second
	callTimeout    = 5 * time.Second
	maxToken       = 4 << 10
)

// New returns a System that keeps in a folder what is needed to open the screen without a dialog. The
// folder is only created once there is something to keep.
func New(folder string) screen.System {
	return &system{folder: folder, connect: func() (*dbus.Conn, error) { return dbus.ConnectSessionBus() }, look: exec.LookPath, inspect: inspect}
}

type system struct {
	folder string
	// These are replaced in tests.
	connect func() (*dbus.Conn, error)
	look    func(program string) (string, error)
	inspect func(ctx context.Context, element string) error

	// opening keeps two attempts from using the same token, which is only good for one.
	opening sync.Mutex

	mu       sync.Mutex
	conn     *dbus.Conn // for everything but captures, which have their own
	programs bool       // GStreamer has everything
}

// bus returns the connection to the session bus for everything but captures.
func (s *system) bus() (*dbus.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil && s.conn.Connected() {
		return s.conn, nil
	}
	conn, err := s.connect()
	if err != nil {
		return nil, err
	}
	s.conn = conn
	return conn, nil
}

func inspect(ctx context.Context, element string) error {
	return exec.CommandContext(ctx, "gst-inspect-1.0", "--exists", element).Run()
}

// needed has the elements of the pipeline, and the packages of Debian and Ubuntu that have them.
var needed = []struct{ element, pack string }{
	{"pipewiresrc", "gstreamer1.0-pipewire"},
	{"videoconvert", "gstreamer1.0-plugins-base"},
	{"videoscale", "gstreamer1.0-plugins-base"},
	{"vp8enc", "gstreamer1.0-plugins-good"},
	{"rtpvp8pay", "gstreamer1.0-plugins-good"},
	{"rtpstreampay", "gstreamer1.0-plugins-good"},
	{"splitmuxsink", "gstreamer1.0-plugins-good"},
	{"matroskamux", "gstreamer1.0-plugins-good"},
}

// missing says what GStreamer lacks, or returns "".
func (s *system) missing(ctx context.Context) string {
	s.mu.Lock()
	ok := s.programs
	s.mu.Unlock()
	if ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	for _, program := range []string{"gst-launch-1.0", "gst-inspect-1.0"} {
		if _, err := s.look(program); err != nil {
			return "FoxTerm needs GStreamer to share the screen. Install the package gstreamer1.0-tools."
		}
	}
	for _, n := range needed {
		if s.inspect(ctx, n.element) == nil {
			continue
		}
		if ctx.Err() != nil {
			return "GStreamer did not answer in time. Try again."
		}
		return "FoxTerm needs a part of GStreamer to share the screen. Install the package " + n.pack + "."
	}
	s.mu.Lock()
	s.programs = true
	s.mu.Unlock()
	return ""
}

// noPortal says why the desktop cannot share the screen, or returns "".
func (s *system) noPortal(ctx context.Context) string {
	const problem = "This desktop does not let apps share the screen and control it. FoxTerm needs GNOME or KDE Plasma on Wayland."
	conn, err := s.bus()
	if err != nil {
		return problem
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	get := func(property string) uint32 {
		var v dbus.Variant
		name, member := property[:strings.LastIndex(property, ".")], property[strings.LastIndex(property, ".")+1:]
		if conn.Object(portalName, portalPath).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, name, member).Store(&v) != nil {
			return 0
		}
		n, _ := v.Value().(uint32)
		return n
	}
	// The first version with ConnectToEIS and with tokens is 2.
	if get(remoteDesktop+".version") < 2 || get(remoteDesktop+".AvailableDeviceTypes")&devices != devices || get(screenCast+".AvailableSourceTypes")&sourceMonitor == 0 {
		return problem
	}
	return ""
}

func (s *system) Status(ctx context.Context) screen.Status {
	out := screen.Status{SetUp: s.token() != "", Clipboard: s.clipboard()}
	if out.Problem = s.missing(ctx); out.Problem == "" {
		out.Problem = s.noPortal(ctx)
	}
	out.Supported = out.Problem == ""
	out.Locked, _ = s.locked(ctx)
	out.Extension = s.extension(ctx)
	return out
}

func (s *system) token() string {
	info, err := os.Lstat(filepath.Join(s.folder, tokenFile))
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxToken {
		return ""
	}
	body, err := os.ReadFile(filepath.Join(s.folder, tokenFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(body))
}

// keep replaces the token. Whoever has it can only use it as this app on this desktop, but nobody else
// needs to read it.
func (s *system) keep(token string) error {
	if token == "" {
		return s.Forget()
	}
	if err := os.MkdirAll(s.folder, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.folder, tokenFile+".*") // with mode 0600
	if err != nil {
		return err
	}
	_, err = f.WriteString(token + "\n")
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = os.Rename(f.Name(), filepath.Join(s.folder, tokenFile))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func (s *system) clipboard() bool {
	info, err := os.Lstat(filepath.Join(s.folder, clipboardFile))
	return err == nil && info.Mode().IsRegular()
}

// keepClipboard notes whether the user has allowed the clipboard with the token.
func (s *system) keepClipboard(allowed bool) error {
	file := filepath.Join(s.folder, clipboardFile)
	if allowed {
		return os.WriteFile(file, nil, 0o600)
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *system) Forget() error {
	if err := s.keepClipboard(false); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(s.folder, tokenFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
