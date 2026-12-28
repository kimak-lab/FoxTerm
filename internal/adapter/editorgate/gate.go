// Package editorgate lets the editors of this computer open projects of other computers, without ssh on those.
//
// An editor starts ssh, and ssh starts FoxTerm, which connects to a socket of the app. The app is the ssh server for
// that connection: the protocol ends here, and what the editor asks for goes over the connection of FoxTerm.
//
// This gives a shell on the other computer, so the user decides about each editor. A click in the window lets one
// connection in, and the same running editor may connect again. All others are asked about in the window. Agents can
// neither click nor answer: only the window may call the methods of Gate, and none of them is a tool of MCP.
//
// It is not a wall against a program that runs as the same user and wants to get through: that can use an editor that
// is connected. See SECURITY.md.
package editorgate

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
)

var (
	// clickTime is how long a click lets a connection in, and answerTime how long a question waits. Only tests change
	// them.
	clickTime  = 2 * time.Minute
	answerTime = time.Minute
	// restTime is how long an editor may connect again after its last connection has ended.
	restTime = 10 * time.Minute
)

const (
	// maxWaiting is how many connections can wait for an answer. An editor tries again by itself.
	maxWaiting = 4
	helloTime  = 5 * time.Second
	openTime   = 20 * time.Second
)

// Link is a connection to another computer for one connection of an editor.
type Link interface {
	Open(ctx context.Context, a api.EditorOpenArgs) (wire.HalfCloser, error)
	Done() <-chan struct{}
	// Stopped reports whether the user of the other computer has ended it.
	Stopped() bool
	Close()
}

type Config struct {
	// Listen opens the socket. It is only open while an editor may connect.
	Listen func() (net.Listener, error)
	// Origin says which editor is at the other end of a connection. chain describes its programs for the user.
	Origin func(net.Conn) (o editor.Origin, chain string, err error)
	// Connect connects to a computer. The error of a user there who has stopped the editors is ErrStopped.
	Connect func(ctx context.Context, computer string, id editor.ID, again bool) (Link, error)
	// Settings writes the settings of ssh for computers, with the key of this server.
	Settings func(computers []string, hostKey string) error
	// Name returns what the user calls a computer.
	Name func(computer string) string
	Log  func(access.Event)
	// OnChange is called when State has changed.
	OnChange func()
}

// ErrStopped means that the user of the other computer has stopped the editors.
var ErrStopped = errors.New("The editors were stopped on the other computer.")

// process is a running editor.
type process struct {
	computer string
	editor   editor.ID
	pid      int
	started  time.Time
}

type click struct {
	computer string
	editor   editor.ID
	until    time.Time
}

// Gate decides which editors may connect. Its methods are for the app window only.
type Gate struct {
	cfg  Config
	conf *ssh.ServerConfig
	key  string // the public key of conf, as in known_hosts

	mu       sync.Mutex
	on       map[string]bool // the computers that the user has turned editors on for
	listener net.Listener
	clicks   []click
	// known are the editors that were let in, with the time until which they may connect again. It counts from the end
	// of their last connection, and is zero while there is one.
	known   map[process]time.Time
	active  []*active
	waiting []*question
	next    int
	closed  bool
	timer   *time.Timer
}

type active struct {
	Connection
	who  process
	stop func()
}

// Connection is an editor that is connected to another computer.
type Connection struct {
	ID       int       `json:"id"`
	Computer string    `json:"computer"`
	Editor   string    `json:"editor"` // its name
	Since    time.Time `json:"since"`
}

// Question asks the user whether an editor may connect.
type Question struct {
	ID       int       `json:"id"`
	Computer string    `json:"computer"`
	Editor   string    `json:"editor"`
	Programs string    `json:"programs"` // where the connection comes from
	Until    time.Time `json:"until"`
}

type question struct {
	Question
	who    process
	answer chan bool
}

// State is what the window shows.
type State struct {
	Connections []Connection `json:"connections"`
	Questions   []Question   `json:"questions"`
}

func New(cfg Config) (*Gate, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, err
	}
	// ssh proves nothing here, and must not: a key would be a secret that other programs can read.
	conf := &ssh.ServerConfig{NoClientAuth: true, ServerVersion: "SSH-2.0-FoxTerm"}
	conf.AddHostKey(signer)
	return &Gate{
		cfg: cfg, conf: conf, key: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))),
		on: map[string]bool{}, known: map[process]time.Time{},
	}, nil
}

// SetComputers says for which computers the user has turned editors on. The others lose their editors.
func (g *Gate) SetComputers(computers []string) error {
	list := slices.Sorted(slices.Values(computers))
	g.mu.Lock()
	on := map[string]bool{}
	for _, c := range list {
		on[c] = true
	}
	var off []string
	for c := range g.on {
		if !on[c] {
			off = append(off, c)
		}
	}
	g.on = on
	g.mu.Unlock()
	for _, c := range off {
		g.Stop(c)
	}
	return g.cfg.Settings(list, g.key)
}

// Allow lets one connection of an editor in, because the user has just asked for it. undo takes that back.
func (g *Gate) Allow(computer string, id editor.ID) (undo func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed || !g.on[computer] {
		return nil, errors.New("Editors are turned off for this computer.")
	}
	if g.listener == nil {
		if g.listener, err = g.cfg.Listen(); err != nil {
			return nil, err
		}
		go g.serve(g.listener)
	}
	c := click{computer, id, time.Now().Add(clickTime)}
	g.clicks = append(g.clicks, c)
	g.scheduleLocked()
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.clicks = slices.DeleteFunc(g.clicks, func(o click) bool { return o == c })
		g.tidyLocked()
	}, nil
}

// Decide answers a question: ok lets the editor in.
func (g *Gate) Decide(id int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, q := range g.waiting {
		if q.ID == id {
			select {
			case q.answer <- ok:
			default: // it was answered already
			}
		}
	}
}

// Stop ends the connections of all editors to a computer. They cannot connect again without another click.
func (g *Gate) Stop(computer string) {
	g.mu.Lock()
	g.forgetLocked(computer)
	var stop []func()
	for _, a := range g.active {
		if a.Computer == computer {
			stop = append(stop, a.stop)
		}
	}
	for _, q := range g.waiting {
		if q.Computer == computer {
			select {
			case q.answer <- false:
			default:
			}
		}
	}
	g.tidyLocked()
	g.mu.Unlock()
	for _, f := range stop {
		f()
	}
}

func (g *Gate) forgetLocked(computer string) {
	g.clicks = slices.DeleteFunc(g.clicks, func(c click) bool { return c.computer == computer })
	for p := range g.known {
		if p.computer == computer {
			delete(g.known, p)
		}
	}
}

// Close ends everything, because the app quits.
func (g *Gate) Close() {
	g.mu.Lock()
	g.closed = true
	on := g.on
	g.mu.Unlock()
	for c := range on {
		g.Stop(c)
	}
}

func (g *Gate) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := State{Connections: []Connection{}, Questions: []Question{}}
	for _, a := range g.active {
		out.Connections = append(out.Connections, a.Connection)
	}
	for _, q := range g.waiting {
		out.Questions = append(out.Questions, q.Question)
	}
	return out
}

// tidyLocked forgets what is too old, and closes the socket when nobody may connect.
func (g *Gate) tidyLocked() {
	now := time.Now()
	g.clicks = slices.DeleteFunc(g.clicks, func(c click) bool { return !now.Before(c.until) })
	for p, until := range g.known {
		if !until.IsZero() && !now.Before(until) {
			delete(g.known, p)
		}
	}
	if g.listener != nil && len(g.clicks) == 0 && len(g.known) == 0 && len(g.waiting) == 0 {
		g.listener.Close()
		g.listener = nil
	}
	g.scheduleLocked()
}

// scheduleLocked calls tidyLocked when the next thing becomes too old.
func (g *Gate) scheduleLocked() {
	var next time.Time
	earlier := func(t time.Time) {
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	for _, c := range g.clicks {
		earlier(c.until)
	}
	for _, until := range g.known {
		earlier(until)
	}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	if !next.IsZero() {
		g.timer = time.AfterFunc(max(time.Until(next), 0)+time.Millisecond, func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.tidyLocked()
		})
	}
}

func (g *Gate) serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go g.handle(c)
	}
}

// handle takes one connection of ssh.
func (g *Gate) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(helloTime))
	line, err := bufio.NewReaderSize(oneByOne{c}, 64).ReadSlice('\n')
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	computer := strings.TrimSuffix(string(line), "\n")

	// The system says who connects, not the program itself.
	origin, chain, err := g.cfg.Origin(c)
	refused := func(why error) {
		g.cfg.Log(access.Event{Event: "open-editor", Result: "refused: " + why.Error() + ": " + access.CleanName(chain), Device: g.name(computer), Editor: origin.Editor.Name()})
	}
	if err != nil {
		refused(err)
		return
	}
	who := process{computer, origin.Editor, origin.PID, origin.Started}
	again, err := g.admit(who, chain)
	if err != nil {
		refused(err)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	id, ok := g.begin(who, func() { cancel(); c.Close() })
	if !ok {
		return // it was stopped meanwhile
	}
	defer g.end(id)
	open, done := context.WithTimeout(ctx, openTime)
	link, err := g.cfg.Connect(open, computer, who.editor, again)
	done()
	if err != nil {
		if errors.Is(err, ErrStopped) {
			g.stoppedThere(computer)
		}
		g.cfg.Log(access.Event{Event: "open-editor", Result: "failed", Device: g.name(computer), Editor: who.editor.Name()})
		return
	}
	defer link.Close()
	g.cfg.Log(access.Event{Event: "open-editor", Result: "ok", Device: g.name(computer), Editor: who.editor.Name()})
	go func() {
		select {
		case <-link.Done():
			if link.Stopped() {
				g.stoppedThere(computer)
			}
			c.Close()
		case <-ctx.Done():
		}
	}()
	serveSSH(ctx, c, g.conf, link)
}

func (g *Gate) name(computer string) string {
	g.mu.Lock()
	on := g.on[computer]
	g.mu.Unlock()
	if !on {
		return "" // it is whatever the program has sent
	}
	return g.cfg.Name(computer)
}

func (g *Gate) stoppedThere(computer string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.forgetLocked(computer)
	g.tidyLocked()
}

var (
	errOff     = errors.New("editors are off for the computer")
	errRefused = errors.New("the user did not allow it")
	errTooMany = errors.New("too many connections wait")
)

// admit returns when an editor may connect. again reports that it was connected before, and that the user has not asked
// for it now.
func (g *Gate) admit(who process, chain string) (again bool, err error) {
	g.mu.Lock()
	g.tidyLocked()
	if g.closed || !g.on[who.computer] {
		g.mu.Unlock()
		return false, errOff
	}
	clicked := slices.IndexFunc(g.clicks, func(c click) bool { return c.computer == who.computer && c.editor == who.editor })
	if clicked >= 0 {
		g.clicks = slices.Delete(g.clicks, clicked, clicked+1)
	}
	if _, known := g.known[who]; known || clicked >= 0 {
		g.known[who] = time.Time{}
		g.scheduleLocked()
		g.mu.Unlock()
		return clicked < 0, nil
	}
	if len(g.waiting) >= maxWaiting {
		g.mu.Unlock()
		return false, errTooMany
	}
	g.next++
	q := &question{Question{g.next, who.computer, who.editor.Name(), chain, time.Now().Add(answerTime)}, who, make(chan bool, 1)}
	g.waiting = append(g.waiting, q)
	g.mu.Unlock()
	g.cfg.OnChange()

	ok := false
	timer := time.NewTimer(answerTime)
	defer timer.Stop()
	select {
	case ok = <-q.answer:
	case <-timer.C:
	}
	g.mu.Lock()
	g.waiting = slices.DeleteFunc(g.waiting, func(o *question) bool { return o == q })
	ok = ok && !g.closed && g.on[who.computer]
	if ok {
		g.known[who] = time.Time{}
	}
	g.tidyLocked()
	g.mu.Unlock()
	g.cfg.OnChange()
	if !ok {
		return false, errRefused
	}
	return false, nil
}

// begin counts a connection. It reports false if the editors of the computer were stopped since admit.
func (g *Gate) begin(who process, stop func()) (id int, ok bool) {
	g.mu.Lock()
	if _, ok := g.known[who]; !ok || g.closed {
		g.mu.Unlock()
		return 0, false
	}
	g.next++
	id = g.next
	g.active = append(g.active, &active{Connection{id, who.computer, who.editor.Name(), time.Now()}, who, stop})
	g.mu.Unlock()
	g.cfg.OnChange()
	return id, true
}

func (g *Gate) end(id int) {
	g.mu.Lock()
	if i := slices.IndexFunc(g.active, func(a *active) bool { return a.ID == id }); i >= 0 {
		who := g.active[i].who
		g.active = slices.Delete(g.active, i, i+1)
		_, known := g.known[who]
		if known && !slices.ContainsFunc(g.active, func(a *active) bool { return a.who == who }) {
			g.known[who] = time.Now().Add(restTime)
		}
	}
	g.tidyLocked()
	g.mu.Unlock()
	g.cfg.OnChange()
}

// oneByOne makes a buffered reader take no more than the line.
type oneByOne struct{ r io.Reader }

func (o oneByOne) Read(p []byte) (int, error) { return o.r.Read(p[:min(len(p), 1)]) }
