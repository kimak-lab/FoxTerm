package host

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
)

// forPorts makes the connection of a device one for ports, as far as the device goes.
func (d *device) forPorts() { d.withStreams(api.PortWindow, api.PortClose) }

func (d *device) withStreams(window, end string) {
	request := func(op string, args any) {
		_ = d.w.JSON(api.Request{Op: op, At: time.Now().UnixMilli(), Args: marshal(args)})
	}
	d.mux.Store(wire.NewMux(wire.MuxConfig{
		Data:   func(id uint32, data []byte) error { return d.w.Stream(id, data) },
		Window: func(id uint32, n int) { request(window, api.PortWindowArgs{Stream: id, Bytes: n}) },
		Abort:  func(id uint32) { request(end, api.PortStreamArgs{Stream: id}) },
	}))
}

// streamEvent passes on what the host says about streams.
func (d *device) streamEvent(m api.Message) bool {
	mux := d.mux.Load()
	if mux == nil {
		return false
	}
	var err error
	switch m.Event {
	case api.PortWindow, api.ScreenClipWindow, api.EditorWindow:
		var a api.PortWindowArgs
		if err = json.Unmarshal(m.Data, &a); err == nil {
			err = mux.Credit(a.Stream, a.Bytes)
		}
	case api.PortClose, api.ScreenClipClose, api.EditorClose:
		var a api.PortStreamArgs
		if err = json.Unmarshal(m.Data, &a); err == nil {
			err = mux.Drop(a.Stream)
		}
	default:
		return false
	}
	if err != nil {
		d.t.Error(m.Event, err)
	}
	return true
}

// toldOff returns the ports that the host has said it has turned off.
func (d *device) toldOff() (out []api.PortArgs) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.events {
		if m.Event != api.PortOff {
			continue
		}
		var a api.PortArgs
		if err := json.Unmarshal(m.Data, &a); err != nil {
			d.t.Error(err)
		}
		out = append(out, a)
	}
	return out
}

// tcpPair returns both ends of a TCP connection on loopback.
func tcpPair() (near, far *net.TCPConn, err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	defer l.Close()
	dialed, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		return nil, nil, err
	}
	accepted, err := l.Accept()
	if err != nil {
		dialed.Close()
		return nil, nil, err
	}
	return dialed.(*net.TCPConn), accepted.(*net.TCPConn), nil
}

// open opens a stream to a port, and returns a connection to it.
func (d *device) stream(projectID string, port int) (*net.TCPConn, *api.Error) {
	near, far, err := tcpPair()
	if err != nil {
		return nil, &api.Error{Code: "test", Message: err.Error()}
	}
	d.t.Cleanup(func() { near.Close(); far.Close() })
	var answer <-chan api.Message
	id, err := d.mux.Load().Open(func(id uint32) (err error) {
		answer, err = d.send(time.Now(), api.PortOpen, api.PortOpenArgs{Stream: id, PortArgs: api.PortArgs{ProjectID: projectID, Port: port}})
		return err
	})
	if err != nil {
		return nil, &api.Error{Code: "test", Message: err.Error()}
	}
	select {
	case m := <-answer:
		if m.Error != nil {
			_ = d.mux.Load().Drop(id)
			return nil, m.Error
		}
	case <-d.ended:
		return nil, &api.Error{Code: "ended"}
	case <-time.After(20 * time.Second):
		return nil, &api.Error{Code: "test", Message: "no answer to port-open"}
	}
	d.mux.Load().Start(id, far)
	_ = near.SetDeadline(time.Now().Add(30 * time.Second))
	return near, nil
}

func (d *device) mustStream(projectID string, port int) *net.TCPConn {
	d.t.Helper()
	conn, err := d.stream(projectID, port)
	if err != nil {
		d.t.Fatalf("port-open %d: %+v", port, err)
	}
	return conn
}

func (d *device) turnOn(projectID string, ports ...int) {
	d.t.Helper()
	if d.mux.Load() == nil {
		d.forPorts()
	}
	for _, port := range ports {
		d.must(api.PortOn, api.PortArgs{ProjectID: projectID, Port: port}, nil)
	}
}

func portOf(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }

// listen listens on one loopback address. A port of 0 is any free one.
func listen(t *testing.T, address string, port int) net.Listener {
	t.Helper()
	network := "tcp4"
	if strings.Contains(address, ":") {
		network = "tcp6"
	}
	l, err := net.Listen(network, net.JoinHostPort(address, strconv.Itoa(port)))
	if err != nil {
		t.Skipf("cannot listen on %s: %v", address, err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

// each calls fn for every connection that l accepts.
func each(l net.Listener, fn func(*net.TCPConn)) {
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				fn(conn.(*net.TCPConn))
			}()
		}
	}()
}

func echo(t *testing.T) int {
	l := listen(t, "127.0.0.1", 0)
	each(l, func(c *net.TCPConn) { _, _ = io.Copy(c, c) })
	return portOf(l)
}

// works reports whether bytes still go through a stream to an echo server.
func works(c net.Conn) bool {
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("hello")); err != nil {
		return false
	}
	got := make([]byte, 5)
	_, err := io.ReadFull(c, got)
	return err == nil && string(got) == "hello"
}

// closes reports whether the connection is closed within a time.
func closes(c net.Conn, within time.Duration) bool {
	_ = c.SetReadDeadline(time.Now().Add(within))
	_, err := io.Copy(io.Discard, c)
	return !errors.Is(err, os.ErrDeadlineExceeded)
}

// freePort returns a number that nothing listens on.
func freePort(t *testing.T) int {
	l := listen(t, "127.0.0.1", 0)
	l.Close()
	return portOf(l)
}

// A program is reached on whichever loopback address it listens, and on ::1 if both have one.
func TestPortsReachLoopback(t *testing.T) {
	serve := func(l net.Listener, name string) {
		s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "%s %s", name, r.URL.Path)
		})}
		go s.Serve(l)
		t.Cleanup(func() { s.Close() })
	}
	four := listen(t, "127.0.0.1", 0)
	serve(four, "four")
	six := listen(t, "::1", 0)
	serve(six, "six")
	// Two servers with one number.
	var both int
	for try := 0; ; try++ {
		first := listen(t, "127.0.0.1", 0)
		second, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(portOf(first))))
		if err == nil {
			both = portOf(first)
			serve(first, "both over IPv4")
			serve(second, "both over IPv6")
			break
		} else if try == 20 {
			t.Skip("no number is free on both addresses", err)
		}
	}

	a := newApp(t)
	p := a.project()
	d, _ := a.approved("Laptop")
	for port, want := range map[int]string{portOf(four): "four", portOf(six): "six", both: "both over IPv6"} {
		d.turnOn(p.ID, port)
		client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				conn, err := d.stream(p.ID, port)
				if err != nil {
					return nil, err
				}
				return conn, nil
			}}}
		// Several at once, as a browser does.
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Go(func() {
				res, err := client.Get(fmt.Sprintf("http://localhost/%d", i))
				if err != nil {
					t.Error(err)
					return
				}
				defer res.Body.Close()
				body, err := io.ReadAll(res.Body)
				if got := fmt.Sprintf("%s /%d", want, i); err != nil || string(body) != got {
					t.Errorf("%q, want %q: %v", body, got, err)
				}
			})
		}
		wg.Wait()
	}
}

// The end of one direction is passed on, and the other one goes on.
func TestPortsKeepHalfClose(t *testing.T) {
	l := listen(t, "127.0.0.1", 0)
	each(l, func(c *net.TCPConn) {
		all, err := io.ReadAll(c)
		fmt.Fprintf(c, "%d %v", len(all), err)
	})
	a := newApp(t)
	p := a.project()
	d, _ := a.approved("Laptop")
	d.turnOn(p.ID, portOf(l))
	conn := d.mustStream(p.ID, portOf(l))
	const size = 3 << 20 // more than the window of a stream
	sent := make(chan error, 1)
	go func() {
		_, err := conn.Write(make([]byte, size))
		conn.CloseWrite()
		sent <- err
	}()
	got, err := io.ReadAll(conn)
	if want := fmt.Sprintf("%d <nil>", size); err != nil || string(got) != want {
		t.Errorf("%q, want %q: %v", got, want, err)
	}
	if err := <-sent; err != nil {
		t.Error(err)
	}
}

// The host dials the two loopback addresses, never a name, and does not wait long for ::1.
func TestPortsDialAddresses(t *testing.T) {
	port := echo(t)
	var mu sync.Mutex
	var dialed []string
	real := dialTCP
	// Registered first, so that it runs after the server has ended.
	t.Cleanup(func() { dialTCP = real })
	a := newApp(t)
	dialTCP = func(ctx context.Context, network, address string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, network+" "+address)
		mu.Unlock()
		if network == "tcp6" {
			<-ctx.Done() // as if nothing answered
			return nil, ctx.Err()
		}
		return real(ctx, network, address)
	}
	p := a.project()
	d, _ := a.approved("Laptop")
	d.turnOn(p.ID, port)
	start := time.Now()
	if !works(d.mustStream(p.ID, port)) {
		t.Error("the port does not work")
	}
	if took := time.Since(start); took < fallbackAfter || took > fallbackAfter+2*time.Second {
		t.Error("it took", took)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{fmt.Sprintf("tcp6 [::1]:%d", port), fmt.Sprintf("tcp4 127.0.0.1:%d", port)}; !slices.Equal(dialed, want) {
		t.Errorf("%q, want %q", dialed, want)
	}
}

// Turning a port off also stops what is still connecting to it.
func TestPortOffWhileConnecting(t *testing.T) {
	real := dialTCP
	t.Cleanup(func() { dialTCP = real })
	a := newApp(t)
	dialing := make(chan struct{}, 2)
	dialTCP = func(ctx context.Context, _, _ string) (net.Conn, error) {
		dialing <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	p := a.project()
	d, _ := a.approved("Laptop")
	d.turnOn(p.ID, 5173)
	answer := make(chan *api.Error, 1)
	go func() { _, err := d.stream(p.ID, 5173); answer <- err }()
	<-dialing
	d.must(api.Ping, nil, nil) // other requests do not wait for it
	start := time.Now()
	d.must(api.PortOff, api.PortArgs{ProjectID: p.ID, Port: 5173}, nil)
	if err := <-answer; err == nil || err.Code != api.PortNotOn {
		t.Errorf("%+v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Error("it took", took)
	}
}

func TestNothingListensOnPort(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, _ := a.approved("Laptop")
	port := freePort(t)
	d.turnOn(p.ID, port)
	_, err := d.stream(p.ID, port)
	if err == nil || err.Code != api.NothingListens || err.Message != fmt.Sprintf("Nothing listens on port %d on the other computer.", port) {
		t.Fatalf("%+v", err)
	}
	d.must(api.Ping, nil, nil)
	// A program that starts later is reached.
	each(listen(t, "127.0.0.1", port), func(c *net.TCPConn) { _, _ = io.Copy(c, c) })
	if !works(d.mustStream(p.ID, port)) {
		t.Error("the port does not work")
	}
}

// A device can only name a number. What is not one gets nothing.
func TestPortArguments(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, _ := a.approved("Laptop")
	d.turnOn(p.ID, 5173)
	base := func(extra string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"projectId":%q%s}`, p.ID, extra))
	}
	for _, extra := range []string{
		``, `,"port":0`, `,"port":-1`, `,"port":65536`, `,"port":1e9`, `,"port":"5174"`, `,"port":"example.com:80"`,
		`,"port":5174,"host":"example.com"`, `,"port":5174,"address":"192.168.1.1"`,
	} {
		if err := d.call(api.PortOn, base(extra), nil); err == nil {
			t.Errorf("port-on %s was accepted", extra)
		}
	}
	for i, extra := range []string{`,"port":0`, `,"port":5174`, `,"port":5173,"host":"example.com"`, `,"port":"example.com:80"`} {
		args := fmt.Sprintf(`{"stream":%d,"projectId":%q%s}`, i+1, p.ID, extra)
		if err := d.call(api.PortOpen, json.RawMessage(args), nil); err == nil {
			t.Errorf("port-open %s was accepted", extra)
		}
	}
	for _, id := range []string{"", "x", p.Name, p.Path} {
		err := d.call(api.PortOn, api.PortArgs{ProjectID: id, Port: 5174}, nil)
		if err == nil || err.Code != api.NotFound {
			t.Errorf("project %q: %+v", id, err)
		}
	}
	// A port is on for one project, not for every one.
	other, err := a.manager.CreateProject("other", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args := api.PortOpenArgs{Stream: 10, PortArgs: api.PortArgs{ProjectID: other.ID, Port: 5173}}
	if err := d.call(api.PortOpen, args, nil); err == nil || err.Code != api.PortNotOn {
		t.Errorf("%+v", err)
	}
	if ports := a.server.State().Ports; len(ports) != 1 || ports[0].Port != 5173 {
		t.Errorf("%+v", ports)
	}

	for port := 1; port < maxPorts; port++ {
		d.turnOn(p.ID, port)
	}
	if err := d.call(api.PortOn, api.PortArgs{ProjectID: p.ID, Port: 9999}, nil); err == nil {
		t.Error("there is no limit on ports")
	}
	d.turnOn(p.ID, 5173) // it is on already
}

// endless is a program that sends without end, and notes when a connection to it ends.
func endless(t *testing.T) (port int, ended <-chan struct{}) {
	l := listen(t, "127.0.0.1", 0)
	done := make(chan struct{}, 16)
	each(l, func(c *net.TCPConn) {
		data := make([]byte, 32<<10)
		for {
			if _, err := c.Write(data); err != nil {
				done <- struct{}{}
				return
			}
		}
	})
	return portOf(l), done
}

// Every way of taking a port away closes its connections within a second, also during a download.
func TestPortsCloseAtOnce(t *testing.T) {
	for name, end := range map[string]func(*app, *device, access.Device, api.PortArgs){
		"the device is removed": func(a *app, _ *device, info access.Device, _ api.PortArgs) {
			if err := a.server.Remove(info.ID); err != nil {
				t.Error(err)
			}
		},
		"remote access is turned off": func(a *app, _ *device, _ access.Device, _ api.PortArgs) { a.server.Close() },
		"the key is replaced": func(a *app, _ *device, _ access.Device, _ api.PortArgs) {
			if err := a.server.ReplaceKey(); err != nil {
				t.Error(err)
			}
		},
		"the device turns it off": func(_ *app, d *device, _ access.Device, port api.PortArgs) {
			d.must(api.PortOff, port, nil)
		},
		"the host turns it off": func(a *app, d *device, info access.Device, port api.PortArgs) {
			a.server.TurnOffPort(info.ID, port.ProjectID, port.Port)
			eventually(t, "the device is told", func() bool { return slices.Equal(d.toldOff(), []api.PortArgs{port}) })
		},
		"the project is removed": func(a *app, d *device, _ access.Device, port api.PortArgs) {
			if err := a.manager.RemoveProject(port.ProjectID); err != nil {
				t.Error(err)
			}
			eventually(t, "the device is told", func() bool { return slices.Equal(d.toldOff(), []api.PortArgs{port}) })
		},
		"the connection ends": func(_ *app, d *device, _ access.Device, _ api.PortArgs) { d.raw.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			port, ended := endless(t)
			a := newApp(t)
			p := a.project()
			d, info := a.approved("Laptop")
			d.turnOn(p.ID, port)
			// One download that is read, and one that is not, which fills every buffer on the way.
			read, unread := d.mustStream(p.ID, port), d.mustStream(p.ID, port)
			if _, err := io.CopyN(io.Discard, read, 4<<20); err != nil {
				t.Fatal(err)
			}
			closed := make(chan bool, 1)
			go func() { closed <- closes(read, 10*time.Second) }()

			start := time.Now()
			end(a, d, info, api.PortArgs{ProjectID: p.ID, Port: port})
			for range 2 {
				select {
				case <-ended:
				case <-time.After(time.Second - time.Since(start)):
					t.Fatal("the program is still connected after a second")
				}
			}
			select {
			case ok := <-closed:
				if !ok || !closes(unread, time.Second) {
					t.Error("the connection of the device is still open")
				}
			case <-time.After(time.Second):
				t.Error("the connection of the device is still open after a second")
			}
			eventually(t, "no port is on", func() bool { return len(a.server.State().Ports) == 0 })
			want := fmt.Sprintf("port-off Laptop %s %d", p.Name, port)
			eventually(t, "it is in the log", func() bool { return slices.Contains(a.portLog(), want) })
		})
	}
}

// portLog returns the entries of the log about ports.
func (a *app) portLog() (out []string) {
	a.t.Helper()
	list, err := a.access.Log.Recent(1000)
	if err != nil {
		a.t.Fatal(err)
	}
	for _, e := range slices.Backward(list) {
		if strings.HasPrefix(e.Event, "port-") {
			out = append(out, fmt.Sprintf("%s %s %s %d", e.Event, e.Device, e.Project, e.Port))
		}
	}
	return out
}

func TestPortsAreLogged(t *testing.T) {
	l := listen(t, "127.0.0.1", 0)
	each(l, func(c *net.TCPConn) { _, _ = io.Copy(c, c) })
	port := portOf(l)
	a := newApp(t)
	p := a.project()
	d, info := a.approved("Laptop")
	d.turnOn(p.ID, port, port) // twice, but it is only turned on once
	conn := d.mustStream(p.ID, port)
	const secret = "GET /reset?token=hunter2 HTTP/1.1\r\n\r\n"
	if _, err := conn.Write([]byte(secret)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, len(secret))); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		d.must(api.PortOff, api.PortArgs{ProjectID: p.ID, Port: port}, nil)
	}
	want := []string{fmt.Sprintf("port-on Laptop work %d", port), fmt.Sprintf("port-off Laptop work %d", port)}
	if got := a.portLog(); !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	list, err := a.access.Log.Recent(1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if strings.HasPrefix(e.Event, "port-") && (e.Result != "ok" || e.DeviceID != info.ID || e.Person != "owner" || e.Time.IsZero()) {
			t.Errorf("%+v", e)
		}
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil || bytes.Contains(body, []byte("hunter2")) || bytes.Contains(body, []byte("/reset")) {
		t.Error("the log has what went through the port", err)
	}
}

func TestPortsInState(t *testing.T) {
	a := newApp(t)
	p := a.project()
	key := newKey(t)
	info, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	terminals := a.connect(key)
	terminals.must("projects", struct{}{}, nil)
	ports := a.connect(key)
	port := echo(t)
	ports.turnOn(p.ID, port)
	conn := ports.mustStream(p.ID, port)
	state := a.server.State()
	if len(state.Connections) != 1 || len(state.Ports) != 1 {
		t.Fatalf("%+v", state)
	}
	if got := state.Ports[0]; got.DeviceID != info.ID || got.ProjectID != p.ID || got.Project != "work" || got.Port != port || got.Since.IsZero() {
		t.Errorf("%+v", got)
	}
	if _, err := a.manager.RenameProject(p.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new name", func() bool { return a.server.State().Ports[0].Project == "renamed" })

	// A second connection for ports, as after the client has connected again, takes the place of the
	// first one.
	ports, before := a.connect(key), ports
	ports.turnOn(p.ID, port)
	if !before.hasEnded(time.Second) {
		t.Fatal("the first connection is still there")
	}
	eventually(t, "one of each", func() bool {
		state := a.server.State()
		return len(state.Connections) == 1 && len(state.Ports) == 1
	})
	conn = ports.mustStream(p.ID, port)

	// Another device, and a port that is not on, are not touched.
	a.server.TurnOffPort("x", p.ID, port)
	a.server.TurnOffPort(info.ID, p.ID, port+1)
	a.server.TurnOffPort(info.ID, "x", port)
	if !works(conn) || len(a.server.State().Ports) != 1 {
		t.Error("the port was turned off")
	}
	a.server.TurnOffPort(info.ID, p.ID, port)
	if !closes(conn, time.Second) || len(a.server.State().Ports) != 0 {
		t.Error("the port is still on")
	}
	ports.turnOn(p.ID, port) // the host does not forbid it
	if !works(ports.mustStream(p.ID, port)) {
		t.Error("the port does not work")
	}

	// Without the connection for terminals, the device is still shown, once.
	terminals.raw.Close()
	eventually(t, "it is gone", func() bool {
		a.server.mu.Lock()
		defer a.server.mu.Unlock()
		return len(a.server.conns) == 1
	})
	if state = a.server.State(); len(state.Connections) != 1 || len(state.Ports) != 1 {
		t.Errorf("%+v", state)
	}
}

// The log tells the connection for ports apart, so that it does not look as if the device had connected
// twice. Such a connection can do nothing but ports, so the log is right about it.
func TestConnectionForPortsOnly(t *testing.T) {
	a := newApp(t)
	p := a.project()
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop"); err != nil {
		t.Fatal(err)
	}
	a.connect(key).must("projects", struct{}{}, nil)
	ports := a.connectAs(key, api.PortsHello("client-1"))
	port := echo(t)
	ports.turnOn(p.ID, port)
	ports.must(api.Ping, nil, nil)
	conn := ports.mustStream(p.ID, port)
	if !works(conn) {
		t.Error("the port does not work")
	}
	for _, op := range []string{"projects", "create-project"} {
		if err := ports.call(op, struct{}{}, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s: %+v", op, err)
		}
	}
	ports.must(api.PortOff, api.PortArgs{ProjectID: p.ID, Port: port}, nil)
	ports.raw.Close()
	eventually(t, "the end is in the log", func() bool {
		return slices.ContainsFunc(a.log(), func(s string) bool { return strings.HasPrefix(s, "disconnect=") })
	})
	got := slices.DeleteFunc(a.log(), func(s string) bool { return !strings.Contains(s, "connect=") })
	want := []string{"connect=ok Laptop", "connect=ok: for ports Laptop", "disconnect=ok: for ports Laptop"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// Turning off one port leaves the others and their connections alone.
func TestPortsAreSeparate(t *testing.T) {
	a := newApp(t)
	p := a.project()
	other, err := a.manager.CreateProject("other", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, _ := a.approved("Laptop")
	first, second := echo(t), echo(t)
	d.turnOn(p.ID, first, second)
	d.turnOn(other.ID, first)
	gone, kept, same := d.mustStream(p.ID, first), d.mustStream(p.ID, second), d.mustStream(other.ID, first)
	d.must(api.PortOff, api.PortArgs{ProjectID: p.ID, Port: first}, nil)
	if !closes(gone, time.Second) {
		t.Error("the connection is still open")
	}
	if !works(kept) || !works(same) {
		t.Error("another port was closed")
	}
}

// A device that does not follow the protocol of streams loses its connection.
func TestPortsProtocol(t *testing.T) {
	a := newApp(t)
	p := a.project()
	port := echo(t)
	args := func(stream uint32) api.PortOpenArgs {
		return api.PortOpenArgs{Stream: stream, PortArgs: api.PortArgs{ProjectID: p.ID, Port: port}}
	}
	for name, break_ := range map[string]func(*device){
		"a stream that was not opened": func(d *device) { _ = d.w.Stream(7, []byte("x")) },
		"a number that is used again": func(d *device) {
			d.must(api.PortOpen, args(3), nil)
			_, _ = d.send(time.Now(), api.PortOpen, args(3))
		},
		"room for a stream that does not exist": func(d *device) {
			_, _ = d.send(time.Now(), api.PortWindow, api.PortWindowArgs{Stream: 9, Bytes: 1})
		},
		"room that was never used": func(d *device) {
			_, _ = d.send(time.Now(), api.PortWindow, api.PortWindowArgs{Bytes: 1})
		},
	} {
		d, _ := a.approved(name)
		d.turnOn(p.ID, port)
		break_(d)
		if !d.hasEnded(time.Second) {
			t.Errorf("%s: still connected", name)
		}
	}

	// Without a port that is on, there are no stream frames at all.
	d, _ := a.approved("Without ports")
	d.must(api.Ping, nil, nil)
	_ = d.w.Stream(1, []byte("x"))
	if !d.hasEnded(time.Second) {
		t.Error("a stream frame was accepted")
	}
	// A stream that is refused or unknown can still be broken off.
	d, _ = a.approved("Laptop")
	d.turnOn(p.ID, port)
	d.must(api.PortClose, api.PortStreamArgs{Stream: 5}, nil)
	d.must(api.Ping, nil, nil)
}

func TestPortsLimitStreams(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, _ := a.approved("Laptop")
	port := echo(t)
	d.turnOn(p.ID, port)
	// Without the streams of the device, which have their own limit.
	open := func(stream uint32) *api.Error {
		return d.call(api.PortOpen, api.PortOpenArgs{Stream: stream, PortArgs: api.PortArgs{ProjectID: p.ID, Port: port}}, nil)
	}
	for i := range wire.MaxStreams {
		if err := open(uint32(i + 1)); err != nil {
			t.Fatalf("%d: %+v", i, err)
		}
	}
	if err := open(wire.MaxStreams + 1); err == nil || err.Code != api.Busy {
		t.Errorf("%+v", err)
	}
	d.must(api.PortClose, api.PortStreamArgs{Stream: 1}, nil)
	if err := open(wire.MaxStreams + 2); err != nil {
		t.Errorf("%+v", err)
	}
}

// A client of the previous version does not know ports, and works as before.
func TestClientWithoutPorts(t *testing.T) {
	a := newApp(t)
	p := a.project()
	shell := a.terminal(p, session.Shell)
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop"); err != nil {
		t.Fatal(err)
	}
	raw := a.begin()
	tls, err := wire.Client(t.Context(), raw, key, wire.Pin(a.access.Key().Public().(ed25519.PublicKey)))
	if err != nil {
		t.Fatal(err)
	}
	old := api.Hello("client-0")
	old.Features = []string{api.FeatureAgents}
	version, hello, err := wire.Greet(tls, old)
	if err != nil || version != 1 || !slices.Equal(hello.Features, []string{api.FeatureAgents, api.FeaturePorts, api.FeatureFiles, api.FeaturePresence, api.FeatureControl, api.FeatureFollow, api.FeatureDrafts, api.FeatureDraftSend, api.FeatureComments, api.FeatureNearby}) {
		t.Fatal(version, hello, err)
	}
	d := &device{t: t, raw: raw, tls: tls, w: wire.NewWriter(tls, wire.MaxToHost), answers: map[uint64]chan api.Message{},
		output: map[uint32]string{}, ended: make(chan struct{}), began: time.Now()}
	go d.read() // it fails the test on a stream frame
	d.must(api.Ping, nil, nil)
	d.must("projects", struct{}{}, nil)
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	eventually(t, "the terminal is shown", func() bool { return d.received(1) > 0 })
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.events {
		if strings.HasPrefix(m.Event, "port-") {
			t.Error("it got", m.Event)
		}
	}
}

// sink is a program that takes what it gets, and notes when a connection to it ends.
func sink(t *testing.T) (port int, ended <-chan struct{}) {
	l := listen(t, "127.0.0.1", 0)
	done := make(chan struct{}, 1024)
	each(l, func(c *net.TCPConn) {
		_, _ = io.Copy(io.Discard, c)
		done <- struct{}{}
	})
	return portOf(l), done
}

// endsWithin waits until n connections to a program have ended.
func endsWithin(t *testing.T, ended <-chan struct{}, n int, within time.Duration) bool {
	t.Helper()
	deadline := time.After(within)
	for range n {
		select {
		case <-ended:
		case <-deadline:
			return false
		}
	}
	return true
}

// A device that does not read what the host sends must not keep its port of a removed project on.
func TestPortsCloseWhileNothingCanBeSent(t *testing.T) {
	port, ended := sink(t)
	a := newApp(t)
	a.useFakeShell()
	p := a.project()
	other, err := a.manager.CreateProject("other", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shell := a.terminal(other, session.Shell)
	d, _ := a.approved("Laptop")
	d.must("projects", struct{}{}, nil)
	d.turnOn(p.ID, port)
	conn := d.mustStream(p.ID, port)
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	eventually(t, "the shell is ready", func() bool { return d.shows(1, fakecli.Prompt) })

	// The device stops reading. Output fills the connection, and pings fill the queue of answers.
	d.gate.Lock()
	defer d.gate.Unlock()
	d.write(api.Request{Op: "input", At: time.Now().UnixMilli(), Args: marshal(api.InputArgs{Watch: 1, Data: fakecli.Flood})})
	a.server.mu.Lock()
	c := a.server.conns[0]
	a.server.mu.Unlock()
	eventually(t, "the queue of answers is full", func() bool {
		if len(c.first) < cap(c.first) {
			d.write(api.Request{ID: 1 << 40, Op: api.Ping})
			return false
		}
		return true
	})
	// The list of projects waits to be sent after this.
	if _, err := a.manager.RenameProject(p.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := a.manager.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if !endsWithin(t, ended, 1, time.Second) {
		_, err := conn.Write([]byte("still here"))
		t.Error("the program is still connected after a second", err)
	}
	if ports := a.server.State().Ports; len(ports) != 0 {
		t.Errorf("%+v", ports)
	}
}

// A project can be removed while a port of it is turned on.
func TestPortOfProjectRemovedMeanwhile(t *testing.T) {
	real := portChecked
	t.Cleanup(func() { portChecked = real })
	a := newApp(t)
	p := a.project()
	portChecked = func() {
		if err := a.manager.RemoveProject(p.ID); err != nil {
			t.Error(err)
		}
		time.Sleep(100 * time.Millisecond) // whatever reacts to the removal has done so
	}
	d, _ := a.approved("Laptop")
	d.forPorts()
	if err := d.call(api.PortOn, api.PortArgs{ProjectID: p.ID, Port: 5173}, nil); err == nil || err.Code != api.NotFound {
		t.Errorf("%+v", err)
	}
	if ports := a.server.State().Ports; len(ports) != 0 {
		t.Errorf("a port of a project that is gone is on: %+v", ports)
	}
}

// A device has one connection for ports, so that all its limits hold for the device.
func TestPortsOneConnectionPerDevice(t *testing.T) {
	port, ended := sink(t)
	a := newApp(t)
	p := a.project()
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop"); err != nil {
		t.Fatal(err)
	}
	other, _ := a.approved("Desktop")
	other.turnOn(p.ID, port)
	others := other.mustStream(p.ID, port)
	terminals, old, next := a.connect(key), a.connect(key), a.connect(key)
	old.turnOn(p.ID, port)
	for range 3 {
		old.mustStream(p.ID, port)
	}
	next.must(api.Ping, nil, nil)
	if old.hasEnded(100 * time.Millisecond) {
		t.Fatal("a connection without ports has replaced the one for ports")
	}

	next.turnOn(p.ID, port)
	if !old.hasEnded(time.Second) || !endsWithin(t, ended, 3, time.Second) {
		t.Fatal("the older connection for ports is still there after a second")
	}
	terminals.must(api.Ping, nil, nil)
	next.mustStream(p.ID, port)
	if _, err := others.Write([]byte("x")); err != nil || other.hasEnded(50*time.Millisecond) {
		t.Error("another device was disconnected", err)
	}
	if ports := a.server.State().Ports; len(ports) != 2 {
		t.Errorf("%+v", ports)
	}
	eventually(t, "the log says why", func() bool {
		list, err := a.access.Log.Recent(100)
		return err == nil && slices.ContainsFunc(list, func(e access.Event) bool {
			return e.Event == api.PortOff && e.Result == "ok: replaced by a new connection"
		})
	})
}

// A device cannot push everything else out of the log with its ports.
func TestPortsDoNotFloodTheLog(t *testing.T) {
	a := newApp(t)
	p := a.project()
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop"); err != nil {
		t.Fatal(err)
	}
	d := a.connect(key)
	d.forPorts()
	for range 200 {
		for _, args := range []api.PortArgs{{ProjectID: p.ID, Port: 0}, {ProjectID: "x", Port: 5173}} {
			if err := d.call(api.PortOn, args, nil); err == nil {
				t.Fatal("accepted", args)
			}
		}
	}
	if got := a.portLog(); len(got) != 1 {
		t.Errorf("%d entries for failures: %.200q", len(got), got)
	}

	// Turning a port on and off is limited, so that each time that it is done is in the log.
	toggle := func(d *device) (done int) {
		for range 300 {
			args := api.PortArgs{ProjectID: p.ID, Port: 5173}
			err := d.call(api.PortOn, args, nil)
			if err == nil {
				done++
			} else if err.Code != api.Busy {
				t.Fatal(err)
			}
			d.must(api.PortOff, args, nil)
		}
		return done
	}
	done := toggle(d)
	if done < 1 || done > maxPorts+3 {
		t.Error(done, "times")
	}
	// Connecting again does not give more.
	again := a.connect(key)
	again.forPorts()
	more := toggle(again)
	if more > 3 {
		t.Error(more, "more times")
	}
	// An entry for each on and off, and one failure for each of the two connections.
	if got, want := len(a.portLog()), 1+2*(done+more)+1; got > want {
		t.Errorf("%d entries, want at most %d", got, want)
	}
	if on := strings.Count(strings.Join(a.portLog(), "\n"), "port-off "); on != done+more {
		t.Errorf("%d times off in the log, want %d", on, done+more)
	}
}

func (d *device) write(req api.Request) {
	d.t.Helper()
	if err := d.w.JSON(req); err != nil {
		d.t.Fatal(err)
	}
}

// What a device turns on by itself stays off if the user here has turned it off, also if the device
// has not heard of that.
func TestPortStaysOffForAutomaticTries(t *testing.T) {
	// It is changed before the app starts, and back after it has ended.
	var checked atomic.Pointer[func()]
	portChecked = func() {
		if f := checked.Load(); f != nil {
			(*f)()
		}
	}
	t.Cleanup(func() { portChecked = func() {} })
	a := newApp(t)
	p := a.project()
	device := newKey(t)
	info, err := a.access.Add(device.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	d := a.connect(device)
	port := echo(t)
	key := api.PortArgs{ProjectID: p.ID, Port: port}
	again := api.PortOnArgs{PortArgs: key, Again: true}
	d.turnOn(p.ID)
	d.must(api.PortOn, again, nil) // nothing was turned off yet
	a.server.TurnOffPort(info.ID, p.ID, port)
	if err := d.call(api.PortOn, again, nil); err == nil || err.Code != api.PortTurnedOff {
		t.Fatalf("%+v", err)
	}
	if len(a.server.State().Ports) != 0 {
		t.Error("it is on")
	}
	// Also over another connection, as after the device has connected again.
	next := a.connect(device)
	next.forPorts()
	if err := next.call(api.PortOn, again, nil); err == nil || err.Code != api.PortTurnedOff {
		t.Fatalf("%+v", err)
	}
	// Turned off while the port is being turned on.
	turnOff := func() { a.server.TurnOffPort(info.ID, p.ID, port) }
	checked.Store(&turnOff)
	refused := next.call(api.PortOn, key, nil)
	checked.Store(nil)
	if refused == nil || refused.Code != api.PortTurnedOff || len(a.server.State().Ports) != 0 {
		t.Fatalf("%+v %+v", refused, a.server.State().Ports)
	}
	// The user of the device asks, and from then on it can also come back by itself.
	next.must(api.PortOn, key, nil)
	next.must(api.PortOff, key, nil)
	next.must(api.PortOn, again, nil)
}
