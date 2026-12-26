package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/hostkeys"
)

// ports are two apps, with a network between them that can be cut.
type ports struct {
	t         *testing.T
	far       *app
	net       *network
	computers *Computers
	computer  string // the ID of far
	project   string // on far, as computers names it
	// block, if set, is what the connection for ports gets instead of the network.
	mu    sync.Mutex
	block error
	dials int // of connections for ports
	// held, if set, keeps the lists of projects of far from arriving until it is closed.
	held chan struct{}
}

func newPorts(t *testing.T) *ports {
	t.Helper()
	p := &ports{t: t, far: newApp(t)}
	p.net = newNetwork(p.far.open)
	p.computers = NewComputers(ComputersConfig{
		Folder: hostkeys.Vault(filepath.Join(t.TempDir(), "remote")), App: "near", OnOutput: func(session.Output) {}, OnChange: func() {},
		Open: p.open,
		OnProjects: func(string, []session.Project) {
			p.mu.Lock()
			held := p.held
			p.mu.Unlock()
			if held != nil {
				<-held
			}
		},
	})
	t.Cleanup(p.computers.Close)
	p.far.approve()
	var err error
	if p.computer, err = p.computers.Add(t.Context(), "Desktop", "me@desktop", "", func(string) {}); err != nil {
		t.Fatal(err)
	}
	made, err := p.far.manager.CreateProject("shop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.project = p.computer + ":" + made.ID
	eventually(t, "online with the project", func() bool {
		state := p.computers.List()[0]
		return state.Status == Online && len(state.Projects) == 1
	})
	return p
}

func (p *ports) open(ctx context.Context, address, command string) (net.Conn, string, error) {
	if ctx.Value(ownConnection{}) != nil {
		p.mu.Lock()
		p.dials++
		block := p.block
		p.mu.Unlock()
		if block != nil {
			return nil, "", block
		}
	}
	return p.net.Open(ctx, address, command)
}

func (p *ports) setBlock(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.block = err
}

func (p *ports) dialed() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dials
}

// of returns what the window shows about a port. The status is empty if the port is not listed.
func (p *ports) of(remote int) Forward {
	for _, c := range p.computers.List() {
		for _, f := range c.Ports {
			if f.ProjectID == p.project && f.Remote == remote {
				return f
			}
		}
	}
	return Forward{}
}

func (p *ports) wait(remote int, what string, ok func(Forward) bool) (f Forward) {
	p.t.Helper()
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if f = p.of(remote); ok(f) {
			return f
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("did not happen: %s; the port is %+v", what, f)
		}
	}
}

func isOn(f Forward) bool { return f.Status == ForwardOn && f.Local != 0 }

// turnOn adds a port to the list if it is not in it, turns it on, and returns the number here.
func (p *ports) turnOn(remote int) int {
	p.t.Helper()
	list, err := p.computers.Ports(p.project)
	if err != nil {
		p.t.Fatal(err)
	}
	if !slices.ContainsFunc(list, func(o Port) bool { return o.Remote == remote }) {
		if err := p.computers.AddPort(p.project, Port{Remote: remote}); err != nil {
			p.t.Fatal(err)
		}
	}
	if err := p.computers.TurnOnPort(p.project, remote); err != nil {
		p.t.Fatal(err)
	}
	return p.wait(remote, "on", isOn).Local
}

// hostPorts are the ports that are on at far.
func (p *ports) hostPorts() (out []int) {
	for _, o := range p.far.server.State().Ports {
		out = append(out, o.Port)
	}
	return out
}

// devServer listens on the loopback of far, which in the tests is this computer too. It answers with
// size bytes, or without end if the size is negative.
func devServer(t *testing.T, size int64) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		chunk := make([]byte, 32<<10)
		for left := size; left != 0; {
			part := chunk
			if left > 0 {
				part = chunk[:min(left, int64(len(chunk)))]
				left -= int64(len(part))
			}
			if _, err := w.Write(part); err != nil {
				return
			}
		}
	})}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	return l.Addr().(*net.TCPAddr).Port
}

// get asks the page behind a number here, on a connection of its own.
func get(number int) (io.ReadCloser, error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", number))
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

func loads(t *testing.T, number int, size int64) {
	t.Helper()
	body, err := get(number)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if n, err := io.Copy(io.Discard, body); err != nil || n != size {
		t.Fatal(n, err)
	}
}

// download starts reading from a port, and returns a channel that is closed when that has ended.
func download(t *testing.T, number int) <-chan struct{} {
	t.Helper()
	body, err := get(number)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(body, make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer body.Close()
		_, _ = io.Copy(io.Discard, body)
	}()
	return ended
}

// numberFree reports whether another program can take a number now.
func numberFree(number int) bool {
	listeners, err := bindLoopback(number)
	closeListeners(listeners)
	return err == nil
}

// Nothing is open until the user turns a port on, also not after the app has started again.
func TestPortsAreOffUntilTurnedOn(t *testing.T) {
	p := newPorts(t)
	remote := devServer(t, 100)
	if len(p.computers.List()[0].Ports) != 0 || p.dialed() != 0 {
		t.Error("something is on in a new installation")
	}
	if err := p.computers.TurnOnPort(p.project, remote); err == nil {
		t.Error("turned on a port that is not in the list")
	}
	if err := p.computers.AddPort(p.project, Port{Remote: remote}); err != nil {
		t.Fatal(err)
	}
	if len(p.computers.List()[0].Ports) != 0 || p.dialed() != 0 || len(p.hostPorts()) != 0 {
		t.Error("adding turns on")
	}
	local := p.turnOn(remote)
	// The dev server has the number here, so another one is taken, and it says why.
	if f := p.of(remote); local == remote || f.Moved != MovedInUse || f.Message != "" {
		t.Errorf("%+v", f)
	}
	loads(t, local, 100)
	if !slices.Equal(p.hostPorts(), []int{remote}) {
		t.Error(p.hostPorts())
	}
	// The host is told what the second connection is for, so that its log does not have two alike.
	log, err := p.far.access.Log.Recent(100)
	if err != nil {
		t.Fatal(err)
	}
	var connects []string
	for _, e := range slices.Backward(log) {
		if e.Event == "connect" {
			connects = append(connects, e.Result)
		}
	}
	if !slices.Equal(connects, []string{"ok", "ok: for ports"}) {
		t.Errorf("%q", connects)
	}

	p.computers.Close()
	next := NewComputers(p.computers.cfg)
	t.Cleanup(next.Close)
	if err := next.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "online", func() bool { return next.List()[0].Status == Online })
	list, err := next.Ports(p.project)
	if err != nil || len(list) != 1 {
		t.Error("the list is gone", list, err)
	}
	time.Sleep(300 * time.Millisecond)
	if len(next.List()[0].Ports) != 0 || !numberFree(local) || len(p.hostPorts()) != 0 || p.dialed() != 1 {
		t.Error("a port is on after a restart", next.List()[0].Ports, p.hostPorts(), p.dialed())
	}
}

// Whatever ends a port frees its number within a second, also with a download that runs.
func TestPortsFreeTheirNumber(t *testing.T) {
	for name, end := range map[string]func(p *ports, remote int) error{
		"turned off":       func(p *ports, remote int) error { return p.computers.TurnOffPort(p.project, remote) },
		"removed":          func(p *ports, remote int) error { return p.computers.RemovePort(p.project, remote) },
		"computer removed": func(p *ports, _ int) error { return p.computers.Remove(p.computer) },
		"app closed":       func(p *ports, _ int) error { p.computers.Close(); return nil },
		"another number chosen": func(p *ports, remote int) error {
			return p.computers.ChangePort(p.project, Port{Remote: remote, Local: 40999})
		},
		"project removed there": func(p *ports, _ int) error {
			return p.far.manager.RemoveProject(strings.TrimPrefix(p.project, p.computer+":"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPorts(t)
			remote := devServer(t, -1)
			local := p.turnOn(remote)
			ended := download(t, local)
			if numberFree(local) {
				t.Fatal("the number is free while the port is on")
			}
			start := time.Now()
			if err := end(p, remote); err != nil {
				t.Fatal(err)
			}
			for !numberFree(local) || len(p.hostPorts()) != 0 {
				if time.Since(start) > time.Second {
					t.Fatal("still there after a second", numberFree(local), p.hostPorts())
				}
				time.Sleep(5 * time.Millisecond)
			}
			select {
			case <-ended:
			case <-time.After(time.Until(start.Add(time.Second))):
				t.Fatal("the download goes on")
			}
			if name != "computer removed" && name != "app closed" {
				if f := p.of(remote); f.Status != "" {
					t.Errorf("%+v", f)
				}
				c, err := p.computers.Get(p.computer)
				if err != nil {
					t.Fatal(err)
				}
				// The connection for ports ends after the last port.
				eventually(t, "no connection for ports", func() bool {
					c.forward.mu.Lock()
					defer c.forward.mu.Unlock()
					return !c.forward.running && c.forward.link == nil
				})
			}
		})
	}
}

// The host says that a port is off on the connection for ports, which can be before the list without
// the project has arrived on the one for terminals. That is not its user turning the port off.
func TestPortOfRemovedProjectBeforeTheList(t *testing.T) {
	p := newPorts(t)
	local := p.turnOn(devServer(t, -1))
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	defer release() // Close waits for what is held
	p.mu.Lock()
	p.held = held
	p.mu.Unlock()
	if err := p.far.manager.RemoveProject(strings.TrimPrefix(p.project, p.computer+":")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the number is free", func() bool { return numberFree(local) })
	if list := p.computers.List()[0]; len(list.Projects) != 1 || len(list.Ports) != 0 {
		t.Errorf("%+v %+v", list.Projects, list.Ports)
	}
	release()
	eventually(t, "the project is gone", func() bool { return len(p.computers.List()[0].Projects) == 0 })
}

// One port that is turned off does not touch the others, and the connection stays.
func TestPortOffKeepsTheOthers(t *testing.T) {
	p := newPorts(t)
	one, two := devServer(t, 10), devServer(t, 20)
	first, second := p.turnOn(one), p.turnOn(two)
	if err := p.computers.TurnOffPort(p.project, one); err != nil {
		t.Fatal(err)
	}
	eventually(t, "off there", func() bool { return slices.Equal(p.hostPorts(), []int{two}) })
	if !numberFree(first) {
		t.Error("the number is not free")
	}
	loads(t, second, 20)
	if again := p.turnOn(one); again != first {
		t.Log("another number than before", again, first)
	}
	if p.dialed() != 1 {
		t.Error("more than one connection for ports", p.dialed())
	}
}

// outage is how long the network is gone. TEST_OUTAGE sets it, for example to 60s.
func outage(t *testing.T) time.Duration {
	t.Helper()
	if s := os.Getenv("TEST_OUTAGE"); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	return 3 * time.Second
}

// The network is gone for a while, either with an error or with silence. The port keeps its number
// here meanwhile, and works again afterwards without the user doing anything.
// A number that the user has chosen for a port that is on goes with the choice: without it, the port
// does not stay on that number with a note that says it was chosen.
func TestPortNumberChoiceTakenBack(t *testing.T) {
	p := newPorts(t)
	remote := devServer(t, 100)
	before := p.turnOn(remote) // another one than remote, which the dev server has here
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	chosen := l.Addr().(*net.TCPAddr).Port
	l.Close()
	change := func(local int) {
		t.Helper()
		if err := p.computers.ChangePort(p.project, Port{Remote: remote, Local: local}); err != nil {
			t.Fatal(err)
		}
	}

	change(0) // nothing was chosen, so nothing changes
	if f := p.of(remote); f.Status != ForwardOn || f.Local != before {
		t.Errorf("%+v", f)
	}
	change(chosen)
	if f := p.of(remote); f.Status != "" {
		t.Errorf("%+v", f)
	}
	if local := p.turnOn(remote); local != chosen || p.of(remote).Moved != MovedChosen {
		t.Errorf("%+v", p.of(remote))
	}
	change(0)
	if f := p.of(remote); f.Status != "" {
		t.Errorf("the choice is gone, but the port keeps it: %+v", f)
	}
	if local := p.turnOn(remote); local == chosen || p.of(remote).Moved != MovedInUse {
		t.Errorf("%+v", p.of(remote))
	}
}

func TestPortsComeBack(t *testing.T) {
	for name, cut := range map[string]bool{"cut": true, "silent": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPorts(t)
			remote := devServer(t, 100)
			local := p.turnOn(remote)
			length := outage(t)
			if !cut {
				length = max(length, pingEvery+pongTimeout+2*time.Second) // until it is noticed
			}
			start := time.Now()
			p.net.set(!cut, cut)
			f := p.wait(remote, "waiting", func(f Forward) bool { return f.Status == ForwardWaiting })
			if f.Local != local || !strings.Contains(f.Message, "Desktop") {
				t.Errorf("%+v", f)
			}
			if numberFree(local) {
				t.Error("another program can take the number")
			}
			begun := time.Now()
			if body, err := get(local); err == nil {
				body.Close()
				t.Error("something answers")
			} else if time.Since(begun) > time.Second {
				t.Error("the connection was not closed at once", err)
			}
			time.Sleep(time.Until(start.Add(length)))
			p.net.set(false, false)
			restored := time.Now()
			f = p.wait(remote, "on again", isOn)
			t.Logf("gone for %v, on again %v later", restored.Sub(start).Round(time.Second), time.Since(restored).Round(time.Millisecond))
			if f.Local != local || f.Message != "" {
				t.Errorf("%+v, before %d", f, local)
			}
			loads(t, local, 100)
			eventually(t, "one port there", func() bool { return slices.Equal(p.hostPorts(), []int{remote}) })
		})
	}
}

func TestPortTurnedOffThere(t *testing.T) {
	p := newPorts(t)
	remote := devServer(t, 100)
	local := p.turnOn(remote)
	device := p.far.server.State().Ports[0].DeviceID
	id := strings.TrimPrefix(p.project, p.computer+":")
	turnedOff := func(f Forward) bool { return f.Status == ForwardOff }
	check := func() {
		t.Helper()
		if f := p.wait(remote, "off", turnedOff); f.Message != "Desktop turned this port off." || f.Local != 0 {
			t.Errorf("%+v", f)
		}
		eventually(t, "the number is free", func() bool { return numberFree(local) })
		if len(p.hostPorts()) != 0 {
			t.Error(p.hostPorts())
		}
	}
	stays := func() {
		t.Helper()
		p.net.set(false, true) // a new connection must not turn it on again
		eventually(t, "offline", func() bool { return p.computers.List()[0].Status != Online })
		p.net.set(false, false)
		eventually(t, "online", func() bool { return p.computers.List()[0].Status == Online })
		time.Sleep(1500 * time.Millisecond)
		check()
	}
	p.far.server.TurnOffPort(device, id, remote)
	check()
	stays()

	// The user can turn it on again.
	local = p.turnOn(remote)
	loads(t, local, 100)

	// The host says so, but it does not arrive before the connection is lost.
	p.net.set(true, false)
	p.far.server.TurnOffPort(device, id, remote)
	time.Sleep(200 * time.Millisecond)
	if !isOn(p.of(remote)) {
		t.Fatal("it has arrived", p.of(remote))
	}
	p.net.mu.Lock()
	for _, c := range p.net.ends {
		c.Close() // what is held is lost with these
	}
	p.net.ends = nil
	p.net.mu.Unlock()
	p.net.set(false, false)
	check()

	local = p.turnOn(remote)
	loads(t, local, 100)
}

// The messages for nothing listening, for a host that is too slow, and for a lost connection differ.
func TestPortMessages(t *testing.T) {
	p := newPorts(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	remote := l.Addr().(*net.TCPAddr).Port
	l.Close()
	local := p.turnOn(remote)
	if local == remote {
		// Nothing listens there, so the number was free. A port of the host that nothing listens on is
		// still needed, and this computer is also the host.
		if err := p.computers.ChangePort(p.project, Port{Remote: remote, Local: freeNumber(t)}); err != nil {
			t.Fatal(err)
		}
		local = p.turnOn(remote)
	}
	if body, err := get(local); err == nil {
		body.Close()
		t.Fatal("something answers")
	}
	f := p.wait(remote, "a message", func(f Forward) bool { return f.Message != "" })
	nothing := fmt.Sprintf("Nothing listens on port %d on Desktop.", remote)
	if f.Message != nothing || f.Status != ForwardOn {
		t.Errorf("%+v", f)
	}

	p.setBlock(&Error{Message: "no route to host"})
	p.net.set(false, true)
	lost := p.wait(remote, "lost", func(f Forward) bool { return f.Status == ForwardWaiting && f.Message != nothing && f.Message != "" }).Message
	p.net.set(false, false)
	eventually(t, "online", func() bool { return p.computers.List()[0].Status == Online })
	p.setBlock(ErrNoAnswer)
	slow := p.wait(remote, "too slow", func(f Forward) bool { return strings.Contains(f.Message, "in time") }).Message
	if lost != "The connection to Desktop was lost. FoxTerm connects again." || slow != "Desktop did not answer in time. FoxTerm tries again." {
		t.Errorf("%q %q", lost, slow)
	}
	p.setBlock(nil)
	p.wait(remote, "on again", isOn)
}

func TestPortThatCannotBeOpenedHere(t *testing.T) {
	p := newPorts(t)
	remote := devServer(t, 1)
	// The chosen number is taken, here by the dev server itself.
	if err := p.computers.AddPort(p.project, Port{Remote: remote, Local: remote}); err != nil {
		t.Fatal(err)
	}
	if err := p.computers.TurnOnPort(p.project, remote); err != nil {
		t.Fatal(err)
	}
	f := p.wait(remote, "off", func(f Forward) bool { return f.Status == ForwardOff })
	if f.Message != fmt.Sprintf("Port %d is in use on this computer.", remote) {
		t.Errorf("%+v", f)
	}
	eventually(t, "off there", func() bool { return len(p.hostPorts()) == 0 })
}

// A host that does not know ports is not sent anything about them.
func TestHostWithoutPorts(t *testing.T) {
	p := newPorts(t)
	c, err := p.computers.Get(p.computer)
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.link.features = []string{api.FeatureAgents}
	c.mu.Unlock()
	if err := p.computers.AddPort(p.project, Port{Remote: 5173}); err != nil {
		t.Fatal(err)
	}
	err = p.computers.TurnOnPort(p.project, 5173)
	if err == nil || err.Error() != "FoxTerm on Desktop is too old for this." {
		t.Error(err)
	}
	if p.dialed() != 0 || len(c.State().Ports) != 0 {
		t.Error("something was tried")
	}
}

// Ports cannot be turned on while the computer is not connected, and a device that is not approved
// anymore keeps none.
func TestPortsNeedTheComputer(t *testing.T) {
	p := newPorts(t)
	remote := devServer(t, 1)
	local := p.turnOn(remote)
	device := p.far.server.State().Ports[0].DeviceID
	if err := p.far.server.Remove(device); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	f := p.wait(remote, "off", func(f Forward) bool { return f.Status == ForwardOff })
	t.Logf("the number was free %v after the device was removed: %s", time.Since(start).Round(time.Millisecond), f.Message)
	if !numberFree(local) || !strings.Contains(f.Message, "not approved") {
		t.Errorf("%+v", f)
	}
	if err := p.computers.TurnOnPort(p.project, remote); !errors.Is(err, errOffline) {
		t.Error(err)
	}
}

// The host turns ports on only so often. The client tries again later.
func TestPortsTurnedOnTooOften(t *testing.T) {
	defer func(old time.Duration) { busyAfter = old }(busyAfter)
	busyAfter = 200 * time.Millisecond
	p := newPorts(t)
	remote := devServer(t, 100)
	if err := p.computers.AddPort(p.project, Port{Remote: remote}); err != nil {
		t.Fatal(err)
	}
	turnOn := func() {
		t.Helper()
		if err := p.computers.TurnOnPort(p.project, remote); err != nil {
			t.Fatal(err)
		}
	}
	for range 64 {
		turnOn()
		p.wait(remote, "on", isOn)
		if err := p.computers.TurnOffPort(p.project, remote); err != nil {
			t.Fatal(err)
		}
		for len(p.hostPorts()) != 0 {
			time.Sleep(time.Millisecond)
		}
	}
	turnOn()
	f := p.wait(remote, "busy", func(f Forward) bool { return f.Message != "" })
	if f.Status != ForwardConnecting || !strings.Contains(f.Message, "too often") {
		t.Errorf("%+v", f)
	}
	loads(t, p.wait(remote, "on", isOn).Local, 100)
}

// Two apps with the same key take the connection for ports from each other. They do that less and
// less often.
func TestPortsReplacedBackOff(t *testing.T) {
	p := newPorts(t)
	remote := devServer(t, 1)
	p.turnOn(remote)
	twin := NewComputers(p.computers.cfg)
	t.Cleanup(twin.Close)
	if err := twin.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the other one is online with the project", func() bool {
		state := twin.List()[0]
		return state.Status == Online && len(state.Projects) == 1
	})
	if err := twin.TurnOnPort(p.project, remote); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	// Each tries at once, then after 1 and 2 more seconds.
	if n := p.dialed(); n < 3 || n > 8 {
		t.Error("connections for ports in 5 seconds:", n)
	}
}

// What the control socket gets for agents has no way to ports.
func TestAgentsHaveNoPorts(t *testing.T) {
	agents := reflect.TypeOf(NewAgents(NewComputers(ComputersConfig{})))
	if agents.NumMethod() == 0 {
		t.Fatal("no methods")
	}
	for i := range agents.NumMethod() {
		if name := agents.Method(i).Name; strings.Contains(name, "Port") || strings.Contains(name, "Forward") || strings.HasPrefix(name, "Turn") {
			t.Error(name)
		}
	}
}

// Typing while a lot goes through a port, without the time of the network. TEST_DOWNLOAD sets the size
// in MiB.
func TestTypingDuringDownload(t *testing.T) {
	size := int64(64)
	if s := os.Getenv("TEST_DOWNLOAD"); s != "" {
		var err error
		if size, err = strconv.ParseInt(s, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	size <<= 20
	p := newPorts(t)
	p.far.useFakeShell()
	info, err := p.far.manager.Start(session.StartOptions{ProjectID: p.far.manager.Projects()[0].ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.computers.Get(p.computer)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	output := 0
	c.cfg.OnOutput = func(o session.Output) {
		mu.Lock()
		defer mu.Unlock()
		output += len(o.Data)
	}
	shown := func() int {
		mu.Lock()
		defer mu.Unlock()
		return output
	}
	id := p.computer + ":" + info.ID
	attached, err := c.Attach(id)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the prompt", func() bool { return shown() > 0 })
	time.Sleep(300 * time.Millisecond)
	key := func() time.Duration {
		before, start := shown(), time.Now()
		if err := c.Input(id, attached.Viewer, "x", ""); err != nil {
			t.Fatal(err)
		}
		for shown() == before {
			if time.Since(start) > 5*time.Second {
				t.Fatal("a key was not shown")
			}
			time.Sleep(100 * time.Microsecond)
		}
		return time.Since(start)
	}
	p95 := func(took []time.Duration) time.Duration {
		slices.Sort(took)
		return took[len(took)*95/100]
	}
	var before []time.Duration
	for range 300 {
		before = append(before, key())
		time.Sleep(3 * time.Millisecond)
	}
	local := p.turnOn(devServer(t, size))
	var during []time.Duration
	downloads, start := 0, time.Now()
	for len(during) < 300 {
		done := make(chan error, 1)
		go func() {
			body, err := get(local)
			if err == nil {
				var n int64
				if n, err = io.Copy(io.Discard, body); err == nil && n != size {
					err = fmt.Errorf("%d bytes of %d", n, size)
				}
				body.Close()
			}
			done <- err
		}()
		for running := true; running; {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
				running = false
				downloads++
			case <-time.After(3 * time.Millisecond):
				during = append(during, key())
			}
		}
	}
	rate := float64(downloads) * float64(size) / time.Since(start).Seconds() / 1e6
	added := p95(during) - p95(before)
	t.Logf("p95 before %v, during %v (%d keys, %d downloads of %d MiB, %.0f MB/s): added %v",
		p95(before), p95(during), len(during), downloads, size>>20, rate, added)
	// The goal is 30 ms. The test allows more, because other tests can run at the same time.
	if added > 200*time.Millisecond {
		t.Error("typing is slow")
	}
}
