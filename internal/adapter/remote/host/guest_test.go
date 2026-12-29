package host

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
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
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// team is an organization that the host belongs to.
type team struct {
	id   string
	key  ed25519.PrivateKey
	root *x509.Certificate
	host ed25519.PrivateKey
}

// sharing is an app with a gate for guests.
type sharing struct {
	*app
	store *guests.Store
	teams map[string]*team
	ahead atomic.Int64 // how much later it is than the clock says
	met   chan GuestConnection
	gate  string // where guests connect
}

func newShared(t *testing.T, orgs ...string) *sharing {
	t.Helper()
	s := &sharing{app: newApp(t), teams: map[string]*team{}, met: make(chan GuestConnection, 9)}
	v := hostkeys.Vault(filepath.Join(t.TempDir(), "guests"))
	must(v.Open())
	s.store = must(guests.Open(guests.Config{Grants: v.File("grants.json"), Known: v.File("known.json"), Met: v.File("met.json"), Internet: v.File("internet.json"), Screens: v.File("screens.json"),
		Now: s.now, OnChange: func() { s.server.GuestsChanged() }}))
	s.server.cfg.Sharing = &Sharing{Store: s.store, OnMeet: func(g GuestConnection) { s.met <- g },
		Cert: func(org string) (ed25519.PrivateKey, []byte, error) {
			o := s.teams[org]
			if o == nil {
				return nil, nil, errors.New("unknown")
			}
			return o.host, o.issue("owner", 1, o.host, cert.Host, s.now().Add(time.Hour)).Raw, nil
		}}
	dir := must(os.MkdirTemp("", "acg")) // short, see newAppScreen
	t.Cleanup(func() { os.RemoveAll(dir) })
	s.gate = filepath.Join(dir, "g")
	l := must(listenAt(s.gate))
	t.Cleanup(func() { l.Close() })
	go s.server.ServeGuests(l)
	for _, id := range orgs {
		key := newKey(t)
		s.teams[id] = &team{id, key, must(cert.NewRoot(id, key, time.Now().AddDate(0, 0, -2))), newKey(t)}
		s.revoke(id, 1, nil)
	}
	return s
}

func (s *sharing) now() time.Time { return time.Now().Add(time.Duration(s.ahead.Load())) }

func (s *sharing) revoke(org string, number int64, members map[string]int64, devices ...string) {
	s.t.Helper()
	o := s.teams[org]
	list := must(revocation.Sign(o.key, revocation.List{Org: org, Epoch: 1, Number: number, Members: members, Devices: devices}))
	if err := s.store.Learn("work", org, o.root.Raw, nil, list); err != nil {
		s.t.Fatal(err)
	}
}

func (o *team) issue(member string, generation int64, key ed25519.PrivateKey, side cert.Side, until time.Time) *x509.Certificate {
	return must(cert.Issue(o.root, o.key, key.Public().(ed25519.PublicKey), cert.Identity{Org: o.id, Member: member, Generation: generation}, side, until.Add(-24*time.Hour), until))
}

func (s *sharing) share(org, member string, p session.Project) {
	s.shareAs(org, member, p, access.Viewer)
}

func (s *sharing) shareAs(org, member string, p session.Project, role access.Role) {
	s.t.Helper()
	g := access.Grant{Guest: access.Guest{Account: "work", Org: org, Member: member}, Name: strings.ToUpper(member), Email: member + "@example.com",
		Role: role, Project: p.ID, Path: p.Path, Expires: s.now().Add(30 * time.Minute)}
	err := s.store.Give(g)
	if role == access.Full {
		err = s.store.GiveFull(g, member)
	}
	if err != nil {
		s.t.Fatal(err)
	}
}

// enter connects with a certificate, and returns an error if the handshake fails.
func (s *sharing) enter(org string, key ed25519.PrivateKey, x *x509.Certificate, tap *recorder) (*device, error) {
	return s.enterWith(api.Hello("guest-1"), org, key, x, tap)
}

func (s *sharing) enterWith(hello wire.Hello, org string, key ed25519.PrivateKey, x *x509.Certificate, tap *recorder) (*device, error) {
	s.t.Helper()
	a := must(dialAt(s.gate))
	s.t.Cleanup(func() { a.Close() })
	tls, err := wire.GuestClient(s.t.Context(), a, key, org, x.Raw, func(shown []*x509.Certificate) error {
		_, err := cert.Verify(shown, s.teams[org].root, cert.Host, s.now())
		return err
	})
	if err != nil {
		return nil, err
	}
	if tap == nil {
		tap = &recorder{}
	}
	return s.greet(a, tls, hello, tap), nil
}

func (s *sharing) guest(org, member string, tap *recorder) (*device, ed25519.PrivateKey) {
	s.t.Helper()
	key := newKey(s.t)
	d, err := s.enter(org, key, s.teams[org].issue(member, 1, key, cert.Client, s.now().Add(24*time.Hour)), tap)
	if err != nil {
		s.t.Fatal(err)
	}
	return d, key
}

// recorder has every byte that a guest has received.
type recorder struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.Write(p)
}

func (r *recorder) has(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return bytes.Contains(r.b.Bytes(), []byte(text))
}

func (d *device) last(event string, out any) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range slices.Backward(d.events) {
		if m.Event == event {
			return json.Unmarshal(m.Data, out) == nil
		}
	}
	return false
}

func (d *device) count(event string) (n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.events {
		if m.Event == event {
			n++
		}
	}
	return n
}

func (s *sharing) named(name string) session.Project {
	s.t.Helper()
	return must(s.manager.CreateProject(name, filepath.Join(s.t.TempDir())))
}

func (s *sharing) shell(p session.Project, name string) session.Info {
	s.t.Helper()
	return must(s.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: name}))
}

// typing is a device of the owner that watches a terminal, and types there.
func (s *sharing) typing(terminal string) func(text string) {
	d, _ := s.approved("Laptop-of-owner")
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: terminal}, nil)
	eventually(s.t, "the shell is ready", func() bool { return d.shows(1, fakecli.Prompt) })
	return func(text string) {
		s.t.Helper()
		half := len(text) / 2
		d.must("input", api.InputArgs{Watch: 1, Data: "echo " + text[:half] + "''" + text[half:] + "\r"}, nil)
		eventually(s.t, "the shell shows "+text, func() bool { return d.shows(1, text) })
	}
}

// All that a guest receives is searched for what is not shared with them.
func TestGuestLearnsNothingElse(t *testing.T) {
	s := newShared(t, "acme")
	s.useFakeShell()
	open, secret := s.named("opened"), s.named("hiddenproject")
	watched, hidden := s.shell(open, "visible"), s.shell(secret, "hiddenterminal")
	echo := s.typing(watched.ID)
	echo("OLDSECRET")
	for i := range 60 { // far above the screen
		echo(fmt.Sprintf("line%dx", i))
	}
	inSecret := s.typing2(hidden.ID)
	s.share("acme", "rani", open)

	var tap recorder
	d, _ := s.guest("acme", "rani", &tap)
	all := s.everything(secret, hidden.ID)
	for op := range ops {
		if err := d.call(op, all[op], nil); err != nil && err.Code != api.NoRight && err.Code != api.NotFound {
			t.Errorf("%s: %+v", op, err)
		}
	}
	d.must("projects", struct{}{}, nil)
	d.must(api.Presence, api.PresenceArgs{Project: secret.ID, Terminal: hidden.ID}, nil)
	d.must("watch", api.WatchArgs{Watch: 7, Terminal: watched.ID}, nil)
	echo("NEWTEXT")
	eventually(t, "the guest sees the new output", func() bool { return d.shows(7, "NEWTEXT") })
	var list []session.Project
	eventually(t, "the guest gets the project", func() bool { return d.last(api.Projects, &list) })
	if len(list) != 1 || list[0].ID != open.ID || list[0].Name != "opened" || len(list[0].Terminals) != 1 || list[0].Terminals[0].Name != "visible" {
		t.Errorf("%+v", list)
	}
	var people api.People
	eventually(t, "the guest gets the people", func() bool { return d.last(api.PeopleChanged, &people) })

	// What happens elsewhere is not even noticed.
	lists, peoples := d.count(api.Projects), d.count(api.PeopleChanged)
	inSecret("SECRETOUTPUT")
	must(s.manager.RenameProject(secret.ID, "hiddenrenamed"))
	s.shell(secret, "hiddenother")
	time.Sleep(500 * time.Millisecond)
	if a, b := d.count(api.Projects), d.count(api.PeopleChanged); a != lists || b != peoples {
		t.Errorf("%d lists and %d of people after something in another project", a-lists, b-peoples)
	}
	for _, text := range []string{"hidden", secret.ID, secret.Path, hidden.ID, open.Path, "OLDSECRET", "line3x", "SECRETOUTPUT", "Laptop-of-owner", "example.com"} {
		if tap.has(text) {
			t.Errorf("a guest has received %q", text)
		}
	}
	if !tap.has("opened") || !tap.has("NEWTEXT") {
		t.Error("this proves nothing: what is shared was not found either")
	}
	// The owner sees who watches, although the guest says to be elsewhere.
	state := s.server.State().Guests
	if len(state) != 1 || state[0].Name != "RANI <rani@example.com>" || !slices.Equal(state[0].Terminals, []string{watched.ID}) {
		t.Errorf("%+v", state)
	}
}

func (s *sharing) typing2(terminal string) func(string) {
	d, _ := s.approved("Second")
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: terminal}, nil)
	eventually(s.t, "the shell is ready", func() bool { return d.shows(1, fakecli.Prompt) })
	return func(text string) {
		d.must("input", api.InputArgs{Watch: 1, Data: "echo " + text + "\r"}, nil)
	}
}

// Everything that the owner may do is refused, also in a project that is shared, and what is new too.
func TestGuestOperations(t *testing.T) {
	// Full has all of them. What a lower role may do is in package access.
	have := append(slices.Collect(maps.Keys(guestOps)), api.Direct) // see handle
	if slices.Sort(have); !slices.Equal(have, slices.Sorted(slices.Values(access.Full.GuestOperations()))) {
		t.Fatalf("guests have %q, and package access says %q", have, access.Full.GuestOperations())
	}
	for _, role := range []access.Role{access.Viewer, access.Proposer, access.Full} {
		t.Run(string(role), func(t *testing.T) {
			t.Parallel()
			s := newShared(t, "acme")
			s.useFakeShell()
			p, secret := s.named("opened"), s.named("secret")
			shell, hidden := s.shell(p, "a"), s.shell(secret, "b")
			s.shareAs("acme", "rani", p, role)
			d := s.approvedGuest("acme", "rani")
			d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
			eventually(t, "the guest sees the shell", func() bool { return d.shows(1, fakecli.Prompt) })
			before := must(json.Marshal(s.manager.Projects()))
			all := s.everything(p, shell.ID)
			all["enroll"], all["new-operation"], all[""] = api.EnrollArgs{Name: "x"}, struct{}{}, struct{}{}
			for op, args := range all {
				if slices.Contains(role.GuestOperations(), op) {
					continue
				}
				if err := d.call(op, args, nil); err == nil || err.Code != api.NoRight {
					t.Errorf("%s: %+v", op, err)
				}
			}
			// What they may do in one project, they may not do in another.
			elsewhere := s.everything(secret, hidden.ID)
			for _, op := range role.GuestOperations() {
				switch op {
				case "projects", "unwatch", api.Presence, api.DraftClose, "input", "resize", "take-control", api.ControlAsk, api.ControlAnswer, api.Direct: // of what they watch, or of no project
					continue
				case "watch":
					elsewhere[op] = api.WatchArgs{Watch: 9, Terminal: hidden.ID}
				}
				if err := d.call(op, elsewhere[op], nil); err == nil || err.Code != api.NotFound {
					t.Errorf("%s in another project: %+v", op, err)
				}
			}
			if after := must(json.Marshal(s.manager.Projects())); !bytes.Equal(before, after) {
				t.Errorf("something has changed:\n%s\n%s", before, after)
			}
			refused := 0
			for _, line := range s.log() {
				if strings.Contains(line, "refused") {
					refused++
				}
			}
			if refused > 2 {
				t.Errorf("%d refusals in the log, so a guest can fill it: %q", refused, s.log())
			}
		})
	}
}

func TestGuestIsRefused(t *testing.T) {
	s := newShared(t, "acme", "other")
	p := s.named("opened")
	s.share("acme", "rani", p)
	key := newKey(t)
	in := func(d time.Duration) time.Time { return time.Now().Add(d) }
	acme := s.teams["acme"]
	s.revoke("acme", 2, map[string]int64{"gone": revocation.All, "rani": 3})
	for name, c := range map[string]struct {
		org  string
		x    *x509.Certificate
		code api.Code
	}{
		"nothing is shared":          {"acme", acme.issue("budi", 1, key, cert.Client, in(time.Hour)), api.NotShared},
		"same name, other org":       {"other", s.teams["other"].issue("rani", 9, key, cert.Client, in(time.Hour)), api.NotShared},
		"removed":                    {"acme", acme.issue("gone", 1, key, cert.Client, in(time.Hour)), api.Removed},
		"groups have changed since":  {"acme", acme.issue("rani", 3, key, cert.Client, in(time.Hour)), api.Removed},
		"over":                       {"acme", acme.issue("rani", 4, key, cert.Client, in(-time.Hour)), api.ClockWrong},
		"certificate as a host":      {"acme", acme.issue("rani", 4, key, cert.Host, in(time.Hour)), ""},
		"certificate of another org": {"acme", s.teams["other"].issue("rani", 4, key, cert.Client, in(time.Hour)), ""},
	} {
		var tap recorder
		a := must(dialAt(s.gate))
		tls, err := wire.GuestClient(t.Context(), a, key, c.org, c.x.Raw, func([]*x509.Certificate) error { return nil })
		if err == nil { // the client only learns with the first read that it was refused
			_, _, err = wire.Greet(tls, api.Hello("guest-1"))
		}
		if c.code == "" {
			if err == nil {
				t.Errorf("%s: let in", name)
			}
			a.Close()
			continue
		}
		if err != nil {
			t.Fatal(name, err)
		}
		d := &device{t: t, raw: a, tls: tls, w: wire.NewWriter(tls, wire.MaxToHost), answers: map[uint64]chan api.Message{}, output: map[uint32]string{}, ended: make(chan struct{}), tap: &tap}
		go d.read()
		if !d.hasEnded(5 * time.Second) {
			t.Errorf("%s: still connected", name)
		}
		var why api.Error
		if !d.last(api.Refused, &why) || why.Code != c.code || why.Message == "" || tap.has("opened") || tap.has(p.ID) {
			t.Errorf("%s: %+v", name, why)
		}
		a.Close()
	}
	if len(s.met) != 0 {
		t.Error("the owner was told about somebody who was refused")
	}
}

// Whatever takes access away does so within a second, and nothing is shown after it.
func TestGuestLosesAccess(t *testing.T) {
	every := guestEvery
	guestEvery = 100 * time.Millisecond
	t.Cleanup(func() { guestEvery = every })
	for name, c := range map[string]struct {
		stays bool // the connection, because of the other project
		take  func(s *sharing, p session.Project, device string)
	}{
		"the owner takes one": {true, func(s *sharing, p session.Project, _ string) {
			_ = s.store.Take(func(g access.Grant) bool { return g.Project == p.ID })
		}},
		"the owner takes all": {false, func(s *sharing, _ session.Project, _ string) {
			_ = s.store.Take(func(access.Grant) bool { return true })
		}},
		"the organization removes the member": {false, func(s *sharing, _ session.Project, _ string) {
			s.revoke("acme", 2, map[string]int64{"rani": revocation.All})
		}},
		"the organization removes the device": {false, func(s *sharing, _ session.Project, device string) {
			s.revoke("acme", 2, nil, device)
		}},
		"the owner signs out": {false, func(s *sharing, _ session.Project, _ string) { _ = s.store.Forget("work") }},
		"the time is over":    {false, func(s *sharing, _ session.Project, _ string) { s.ahead.Store(int64(31 * time.Minute)) }},
		"the project moves": {true, func(s *sharing, p session.Project, _ string) {
			must(s.manager.ChangeProjectFolder(p.ID, s.t.TempDir()))
		}},
		"the app closes": {false, func(s *sharing, _ session.Project, _ string) { s.server.Close() }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShared(t, "acme")
			s.useFakeShell()
			p, other := s.named("opened"), s.named("second")
			shell := s.shell(p, "a")
			for _, x := range []session.Project{p, other} {
				s.share("acme", "rani", x)
			}
			d, key := s.guest("acme", "rani", nil)
			d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
			d.must("projects", struct{}{}, nil)
			eventually(t, "the guest sees the shell", func() bool { return d.shows(1, fakecli.Prompt) })
			start := time.Now()
			c.take(s, p, proof.Thumbprint(key.Public().(ed25519.PublicKey)))
			eventually(t, "it is over", func() bool { return d.count(api.End) > 0 || d.hasEnded(0) })
			if took := time.Since(start); took > time.Second && name != "the project moves" {
				t.Errorf("after %v", took)
			}
			if d.hasEnded(300*time.Millisecond) == c.stays {
				t.Errorf("the connection should stay: %v", c.stays)
			}
			if !c.stays {
				return
			}
			if err := d.call("watch", api.WatchArgs{Watch: 2, Terminal: shell.ID}, nil); err == nil || err.Code != api.NotFound {
				t.Errorf("watched again: %+v", err)
			}
			eventually(t, "the list has only the other project", func() bool {
				var list []session.Project
				return d.last(api.Projects, &list) && len(list) == 1 && list[0].ID == other.ID
			})
		})
	}
}

func TestGuestRenews(t *testing.T) {
	every := guestEvery
	guestEvery = 50 * time.Millisecond
	t.Cleanup(func() { guestEvery = every })
	s := newShared(t, "acme")
	s.share("acme", "rani", s.named("opened"))
	acme, key, other := s.teams["acme"], newKey(t), newKey(t)
	d := must(s.enter("acme", key, acme.issue("rani", 1, key, cert.Client, s.now().Add(5*time.Minute)), nil))
	for name, x := range map[string]*x509.Certificate{
		"of another device": acme.issue("rani", 1, other, cert.Client, s.now().Add(time.Hour)),
		"of another member": acme.issue("budi", 1, key, cert.Client, s.now().Add(time.Hour)),
		"of a host":         acme.issue("rani", 1, key, cert.Host, s.now().Add(time.Hour)),
	} {
		if err := d.call(api.Renew, api.CertArgs{Cert: x.Raw}, nil); err == nil {
			t.Errorf("a certificate %s was taken", name)
		}
	}
	d.must(api.Renew, api.CertArgs{Cert: acme.issue("rani", 1, key, cert.Client, s.now().Add(20*time.Minute)).Raw}, nil)
	s.ahead.Store(int64(15 * time.Minute))
	if d.hasEnded(300 * time.Millisecond) {
		t.Fatal("ended with the first certificate")
	}
	s.ahead.Store(int64(26 * time.Minute))
	if !d.hasEnded(2 * time.Second) {
		t.Error("goes on after the last certificate")
	}
}

func TestGuestsAndPresence(t *testing.T) {
	s := newShared(t, "acme", "other")
	s.useFakeShell()
	p, private := s.named("opened"), s.named("private")
	shell, inPrivate := s.shell(p, "a"), s.shell(private, "b")
	for _, m := range []string{"rani", "budi"} {
		s.share("acme", m, p)
	}
	s.share("other", "eve", p)
	s.server.SetWindow(Window{Open: true, Project: private.ID, Terminal: inPrivate.ID})
	at := api.PresenceArgs{Project: p.ID, Terminal: shell.ID}
	rani, _ := s.guest("acme", "rani", nil)
	budi, _ := s.guest("acme", "budi", nil)
	eve, _ := s.guest("other", "eve", nil)
	for _, d := range []*device{rani, budi, eve} {
		d.must(api.Presence, at, nil)
	}
	names := func(l []api.Someone) (out []string) {
		for _, x := range l {
			out = append(out, x.Person.ID+" "+x.Person.Name+" "+x.Device+" "+x.Project)
		}
		slices.Sort(out)
		return out
	}
	// The window of the owner is in a project that is not shared.
	person := func(org, member string) string {
		return guestID(access.Guest{Account: "work", Org: org, Member: member}, "member "+member) + " " + strings.ToUpper(member) + "  " + p.ID
	}
	want := map[*device][]string{
		rani: slices.Sorted(slices.Values([]string{person("acme", "budi"), person("acme", "rani"), "owner   "})),
		eve:  {person("other", "eve"), "owner   "},
	}
	for d, w := range want {
		eventually(t, fmt.Sprintf("%q", w), func() bool {
			var got api.People
			return d.last(api.PeopleChanged, &got) && slices.Equal(names(got.People), w)
		})
	}
	eventually(t, "the owner sees all", func() bool { return len(s.server.People()) == 4 })
	// Another computer of the owner is only there for guests while it is in their project.
	laptop, _ := s.approved("Laptop")
	sees := func() bool {
		return slices.ContainsFunc(s.server.peopleOf("guest-rani", s.server.allGuests()[0]), func(o api.Someone) bool {
			return o.ID != api.HostWindow && !strings.HasPrefix(o.ID, "guest-")
		})
	}
	for _, c := range []struct {
		at   api.PresenceArgs
		seen bool
	}{{api.PresenceArgs{Project: private.ID, Terminal: inPrivate.ID}, false}, {at, true}, {api.PresenceArgs{Project: p.ID, Hide: true}, false}} {
		laptop.must(api.Presence, c.at, nil)
		if sees() != c.seen {
			t.Errorf("%+v: a guest should see the computer: %v", c.at, c.seen)
		}
	}
	laptop.raw.Close()
	for range 3 {
		if g := <-s.met; g.Name == "" || g.Device == "" {
			t.Errorf("%+v", g)
		}
	}
	// Coming back is not the first time.
	again, key := s.guest("acme", "rani", nil)
	<-s.met
	again.raw.Close()
	back := must(s.enter("acme", key, s.teams["acme"].issue("rani", 1, key, cert.Client, s.now().Add(time.Hour)), nil))
	back.must(api.Ping, struct{}{}, nil)
	if len(s.met) != 0 {
		t.Error("the owner is told again")
	}
}

// Connections of guests that say nothing do not push out a computer of the owner that is about to connect.
func TestSilentGuests(t *testing.T) {
	s := newShared(t, "acme")
	first := s.begin()
	for range 3 * maxWaiting {
		a, b := net.Pipe()
		t.Cleanup(func() { a.Close() })
		s.server.waitIn(&s.server.guestsWaiting, b)
	}
	_ = first.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	var timeout net.Error
	if _, err := first.Read(make([]byte, 1)); !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Error("the computer of the owner was closed:", err)
	}
	if n := len(s.server.guestsWaiting); n > maxWaiting {
		t.Error(n)
	}
}

func TestTooManyGuests(t *testing.T) {
	s := newShared(t, "acme")
	p := s.named("opened")
	s.share("acme", "rani", p)
	s.share("acme", "budi", p)
	for range maxGuestsOf {
		d, _ := s.guest("acme", "rani", nil)
		d.must(api.Ping, struct{}{}, nil)
	}
	d, _ := s.guest("acme", "rani", nil)
	var why api.Error
	if !d.hasEnded(5*time.Second) || !d.last(api.Refused, &why) || why.Code != api.Busy {
		t.Errorf("%+v", why)
	}
	budi, _ := s.guest("acme", "budi", nil)
	budi.must(api.Ping, struct{}{}, nil)
}

// Nothing but the fact that it waits reaches a device that the owner has not let in, whatever it asks for.
func TestNothingBeforeApproval(t *testing.T) {
	old := stillEvery
	stillEvery = 50 * time.Millisecond
	defer func() { stillEvery = old }()
	s := newShared(t, "acme")
	s.share("acme", "budi", s.named("top-secret"))
	place := guests.Place{Account: "work", Org: "acme"}
	enter := func(key ed25519.PrivateKey) (net.Conn, *wire.Conn, *wire.Reader) {
		a, b := net.Pipe()
		go s.server.ServeRelayed(t.Context(), b, guests.Place{Account: "work", Org: "acme"})
		x := s.teams["acme"].issue("budi", 1, key, cert.Client, s.now().Add(time.Hour))
		tls := must(wire.GuestClient(t.Context(), a, key, "acme", x.Raw, func([]*x509.Certificate) error { return nil }))
		if _, _, err := wire.Greet(tls, api.Hello("guest")); err != nil {
			t.Fatal(err)
		}
		return a, tls, wire.NewReader(tls, wire.MaxToClient)
	}
	next := func(r *wire.Reader) (m api.Message) {
		t.Helper()
		_, body, err := r.Next()
		if err != nil || json.Unmarshal(body, &m) != nil {
			t.Fatal(err)
		}
		return m
	}
	// It is off as long as nobody turns it on.
	raw, _, r := enter(newKey(t))
	if m := next(r); m.Event != api.Refused || !bytes.Contains(m.Data, []byte(api.NoInternet)) {
		t.Errorf("%+v", m)
	}
	raw.Close()
	if err := s.store.SetInternet(place, true); err != nil {
		t.Fatal(err)
	}

	raw, tls, r := enter(newKey(t))
	go func() { _ = wire.NewWriter(tls, wire.MaxToHost).JSON(api.Request{ID: 1, Op: "projects"}) }()
	for range 5 {
		if m := next(r); m.Event != api.Approval || string(m.Data) != `{"waiting":true}` || m.ID != 0 {
			t.Fatalf("%+v %s", m, m.Data)
		}
	}
	if len(s.server.State().Guests) != 0 || len(s.met) != 0 {
		t.Error("it counts as a guest")
	}
	// Another device of the same member waits its turn, and what is asked for is taken away at once with the share.
	other, _, r2 := enter(newKey(t))
	if m := next(r2); m.Event != api.Refused || !bytes.Contains(m.Data, []byte(api.EnrollBusy)) {
		t.Errorf("%+v", m)
	}
	other.Close()
	if err := s.store.Take(func(access.Grant) bool { return true }); err != nil {
		t.Fatal(err)
	}
	for m := next(r); m.Event != api.Refused; m = next(r) {
	}
	raw.Close()
	eventually(t, "the request is gone", func() bool { return len(s.server.State().Requests) == 0 })
}
