package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"foxterm/internal/domain/notify"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	localsettings "foxterm/internal/infra/settings"
	"foxterm/internal/infra/storage"
	"foxterm/internal/usecase/notices"
	"foxterm/internal/usecase/sessions"
)

// fakeDesktop records what would go to the system.
type fakeDesktop struct {
	startErr, checkErr error
	// hang keeps every send waiting until it is closed, and entered is told when a send begins.
	hang, entered chan struct{}

	mu       sync.Mutex
	clicked  func(id string)
	sendErr  error
	calls    []string
	messages []message
	stopped  bool
}

func (f *fakeDesktop) start(context.Context, application.ServiceOptions) error { return f.startErr }
func (f *fakeDesktop) check(context.Context) error                             { return f.checkErr }
func (f *fakeDesktop) onClick(clicked func(id string))                         { f.clicked = clicked }

func (f *fakeDesktop) stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = true
	return nil
}

func (f *fakeDesktop) send(m message) error {
	if f.hang != nil {
		wake(f.entered)
		<-f.hang
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "send "+m.id)
	f.messages = append(f.messages, m)
	return f.sendErr
}

func (f *fakeDesktop) withdraw(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "withdraw "+id)
	return nil
}

func (f *fakeDesktop) recorded() ([]string, []message, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls), slices.Clone(f.messages), f.stopped
}

func startNotifications(t *testing.T, d desktop) *NotificationService {
	t.Helper()
	defaults := settings.Default().Notifications
	s := &NotificationService{notifier: newNotifier(d, func() settings.Notifications { return defaults })}
	if err := s.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatalf("the app would not open: %v", err)
	}
	t.Cleanup(func() { _ = s.ServiceShutdown() })
	return s
}

const marker = "MARKER"

// markedSession has a marker in every text of a session that a notification must not tell, also in
// fields that are added later.
func markedSession(status session.Status) session.Info {
	var i session.Info
	var fill func(v reflect.Value, path string)
	fill = func(v reflect.Value, path string) {
		switch v.Kind() {
		case reflect.String:
			v.SetString(marker + path)
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem(), path)
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			fill(v.Index(0), path)
		case reflect.Struct:
			for _, field := range reflect.VisibleFields(v.Type()) {
				if field.IsExported() {
					fill(v.FieldByIndex(field.Index), path+"."+field.Name)
				}
			}
		}
	}
	fill(reflect.ValueOf(&i).Elem(), "")
	i.Project, i.Name, i.Kind, i.Status = "online-shop", "api", session.Claude, status
	i.Turn = &session.Turn{Number: 1, Started: time.Now().Add(-time.Minute), Ended: time.Now(), End: session.TurnFinished}
	return i
}

// told lets rules notify about the sessions, after they have waited long enough.
func told(r *notify.Rules, sessions ...session.Info) {
	now := time.Now()
	r.Update(now, notify.State{Sessions: sessions})
	r.Update(now.Add(2*time.Second), notify.State{Sessions: sessions})
}

func TestNotificationsTellNothingOfTheSession(t *testing.T) {
	failed := markedSession(session.Idle)
	failed.Turn.End = session.TurnFailed
	var several []session.Info
	for n := range 4 {
		i := markedSession(session.Permission)
		i.ID += fmt.Sprint(n)
		several = append(several, i)
	}
	for title, sessions := range map[string][]session.Info{
		"online-shop/api needs your permission": {markedSession(session.Permission)},
		"online-shop/api asks a question":       {markedSession(session.Question)},
		"online-shop/api wants to send":         {markedSession(session.Confirm)},
		"online-shop/api has finished":          {markedSession(session.Idle)},
		"online-shop/api has failed":            {failed},
		"4 sessions need you":                   several,
	} {
		d := &fakeDesktop{}
		s := startNotifications(t, d)
		told(notify.NewRules(s.notifier), sessions...)
		_ = s.ServiceShutdown() // sends what is queued
		_, messages, _ := d.recorded()
		if len(messages) != 1 {
			t.Fatalf("%s: sent %+v", title, messages)
		}
		m := messages[0]
		body := "Claude Code"
		if len(sessions) > 1 {
			body = ""
		}
		if m.title != title || m.body != body || m.id == "" {
			t.Errorf("sent %+v, want title %q and body %q", m, title, body)
		}
		if data := fmt.Sprintf("%#v", m); strings.Contains(data, marker) {
			t.Errorf("%s: tells too much: %s", title, data)
		}
	}
}

func TestPlainText(t *testing.T) {
	got := notices.Plain("<b>R&D</b>\n\tapi\x1b[31m \u202egnp.exe\u200b\u2028end \xff")
	want := "<b>R&D</b>  api [31m gnp.exe end \ufffd"
	if runtime.GOOS == "linux" {
		want = "‹b›R＆D‹/b›  api [31m gnp.exe end \ufffd"
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// choose makes the notifications that are sent from now on have these choices.
func choose(s *NotificationService, details, sound bool) {
	c := settings.Default().Notifications
	c.Details, c.Sound = details, sound
	s.notifier.choices = func() settings.Notifications { return c }
}

// sentBody returns the body of the notification that x gives a user who wants details.
func sentBody(t *testing.T, x notify.Notification) string {
	t.Helper()
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	choose(s, true, false)
	s.notifier.Send(x)
	_ = s.ServiceShutdown()
	_, messages, _ := d.recorded()
	if len(messages) != 1 {
		t.Fatalf("sent %+v", messages)
	}
	return messages[0].body
}

func TestNotificationNamesTheOrganization(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	s.notifier.organization = func(projectID string) string {
		return map[string]string{"shop": "Acme\n" + strings.Repeat("x", 100)}[projectID]
	}
	s.notifier.Send(notify.Notification{ID: "a", Count: 1, Kind: notify.NeedsPermission, Session: session.Info{Kind: session.Claude, ProjectID: "shop"}})
	s.notifier.Send(notify.Notification{ID: "b", Count: 1, Kind: notify.NeedsPermission, Session: session.Info{Kind: session.Claude, ProjectID: "docs"}})
	s.notifier.Send(notify.Notification{ID: "c", Count: 4})
	s.notifier.close()
	_, sent, _ := d.recorded()
	if len(sent) != 3 || sent[1].body != "Claude Code" || sent[2].body != "" {
		t.Fatalf("%+v", sent)
	}
	// A server has chosen the name.
	if got := sent[0].body; !strings.HasPrefix(got, "Claude Code · Acme xxx") || len([]rune(got)) > 60 {
		t.Errorf("%q", got)
	}
}

func TestNotificationDetails(t *testing.T) {
	claude := func(kind notify.Kind, i session.Info) notify.Notification {
		i.Kind = session.Claude
		return notify.Notification{ID: "a", Count: 1, Kind: kind, Session: i}
	}
	permission := func(waiting ...string) string {
		return sentBody(t, claude(notify.NeedsPermission, session.Info{Waiting: waiting}))
	}
	answer := func(text string) string {
		return sentBody(t, claude(notify.HasFinished, session.Info{LastMessage: text}))
	}

	// Markup, control characters, characters that change the direction of text, and new lines.
	got := permission("Bash echo <b>a</b> && b\x1b[31m\u202e\x00\r\nrm c", "Bash second")
	want := "Claude Code: Bash echo <b>a</b> && b [31m   rm c"
	if runtime.GOOS == "linux" {
		want = "Claude Code: Bash echo ‹b›a‹/b› ＆＆ b [31m   rm c"
	}
	if got != want {
		t.Errorf("command: got %q, want %q", got, want)
	}
	// A question is not a command, also if it was asked first.
	question := `AskUserQuestion {"questions":[]}`
	if got := permission(question, "Bash ls"); got != "Claude Code: Bash ls" {
		t.Errorf("command after a question: %q", got)
	}
	for _, waiting := range [][]string{nil, {question}} {
		if got := permission(waiting...); got != "Claude Code" {
			t.Errorf("without a command: %q", got)
		}
	}
	if got := answer(" \n\t "); got != "Claude Code" {
		t.Errorf("blank answer: %q", got)
	}

	// The length counts characters, not bytes, and not the ones that are dropped.
	for _, r := range []string{"a", "é", "界", "ק", "🦊"} {
		full := strings.Repeat(r, notices.DetailLength)
		if got := answer("\u200b" + full + "\u200b"); got != "Claude Code: "+full {
			t.Errorf("%s at the limit: %q", r, got)
		}
		if got := answer(full + r); got != "Claude Code: "+full+"…" {
			t.Errorf("%s over the limit: %q", r, got)
		}
		if got := permission(full + r); got != "Claude Code: "+full+"…" {
			t.Errorf("%s in a long command: %q", r, got)
		}
	}
	// A cut through a joined emoji leaves no joiner behind.
	start := strings.Repeat("a", notices.DetailLength-2)
	if got := answer(start + "👩\u200d💻"); got != "Claude Code: "+start+"👩…" {
		t.Errorf("cut emoji: %q", got)
	}

	// The other kinds have no detail, and neither has a notification about several sessions.
	full := session.Info{Waiting: []string{marker}, LastMessage: marker, Error: marker}
	for _, kind := range []notify.Kind{notify.AsksQuestion, notify.WantsToSend, notify.HasFailed} {
		if got := sentBody(t, claude(kind, full)); got != "Claude Code" {
			t.Errorf("%s: %q", kind, got)
		}
	}
	if got := sentBody(t, notify.Notification{ID: "a", Count: 4}); got != "" {
		t.Errorf("several sessions: %q", got)
	}
}

func TestNotificationSound(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	for n, sound := range []bool{false, true} {
		choose(s, false, sound)
		s.notifier.Send(notify.Notification{ID: fmt.Sprint(n), Count: 4})
		if err := s.SendTest(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.ServiceShutdown()
	_, messages, _ := d.recorded()
	var got []bool
	for _, m := range messages {
		got = append(got, m.sound)
	}
	if want := []bool{false, false, true, true}; !slices.Equal(got, want) {
		t.Errorf("sound of %+v = %v, want %v", messages, got, want)
	}
}

func TestNotificationsThatCannotStart(t *testing.T) {
	d := &fakeDesktop{startErr: errors.New("registry is locked")}
	s := startNotifications(t, d)
	s.notifier.Send(notify.Notification{ID: "a", Count: 4})
	s.notifier.Withdraw("a")
	if got := s.Problem(); got != "registry is locked" {
		t.Errorf("problem = %q", got)
	}
	_ = s.ServiceShutdown()
	if calls, _, stopped := d.recorded(); len(calls) > 0 || stopped {
		t.Errorf("used after a failed start: %v, stopped %v", calls, stopped)
	}
}

func TestNotificationServiceThatHangs(t *testing.T) {
	d := &fakeDesktop{hang: make(chan struct{}), entered: make(chan struct{}, 1)}
	s := startNotifications(t, d)
	start := time.Now()
	s.notifier.Send(notify.Notification{ID: "a", Count: 4})
	<-d.entered
	s.notifier.Send(notify.Notification{ID: "b", Count: 4})
	s.notifier.Send(notify.Notification{ID: "b", Count: 5})
	s.notifier.Withdraw("b")
	s.notifier.Send(notify.Notification{ID: "c", Count: 4})
	s.notifier.Withdraw("a")
	if took := time.Since(start); took > time.Second {
		t.Errorf("sending took %v", took)
	}
	start = time.Now()
	_ = s.ServiceShutdown()
	if took := time.Since(start); took > stopWait+time.Second {
		t.Errorf("closing took %v", took)
	}

	// The service answers after all: only the last thing for each ID is left to do.
	close(d.hang)
	<-s.notifier.done
	calls, _, stopped := d.recorded()
	if want := []string{"send a", "withdraw b", "send c", "withdraw a"}; !slices.Equal(calls, want) || !stopped {
		t.Errorf("calls = %v, stopped %v, want %v", calls, stopped, want)
	}
}

func TestNotificationProblems(t *testing.T) {
	d := &fakeDesktop{checkErr: errors.New("no notification service")}
	if got := startNotifications(t, d).Problem(); got != "no notification service" {
		t.Errorf("problem = %q", got)
	}

	d = &fakeDesktop{sendErr: errors.New("turned off")}
	s := startNotifications(t, d)
	s.notifier.Send(notify.Notification{ID: "a", Count: 4})
	eventually(t, func() bool { return s.Problem() == "turned off" })
	d.mu.Lock()
	d.sendErr = nil
	d.mu.Unlock()
	s.notifier.Send(notify.Notification{ID: "a", Count: 5})
	eventually(t, func() bool { return s.Problem() == "" })
}

func TestPageCannotSendNotifications(t *testing.T) {
	// Wails lets the page call every exported method of a service, except the ones that start and stop it.
	typ := reflect.TypeFor[*NotificationService]()
	var methods []string
	for n := range typ.NumMethod() {
		methods = append(methods, typ.Method(n).Name)
	}
	if want := []string{"Problem", "SendTest", "ServiceShutdown", "ServiceStartup"}; !slices.Equal(methods, want) {
		t.Errorf("methods = %v, want %v", methods, want)
	}
	// What the page can call takes nothing from it that could end up in a notification.
	for name, want := range map[string][]reflect.Type{
		"Problem":  {typ},
		"SendTest": {typ, reflect.TypeFor[context.Context]()},
	} {
		m, _ := typ.MethodByName(name)
		var in []reflect.Type
		for n := range m.Type.NumIn() {
			in = append(in, m.Type.In(n))
		}
		if !slices.Equal(in, want) {
			t.Errorf("%s takes %v", name, in)
		}
	}
}

func TestSendTest(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	for range 2 {
		if err := s.SendTest(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	s.notifier.withdrawTest()
	s.notifier.withdrawTest()
	_ = s.ServiceShutdown()
	calls, messages, _ := d.recorded()
	if len(messages) != 2 {
		t.Fatalf("sent %+v", messages)
	}
	// The second test takes the place of the first one, and shows as a new one.
	first, second := messages[0], messages[1]
	want := []string{"send " + first.id, "withdraw " + first.id, "send " + second.id, "withdraw " + second.id}
	if first.id == second.id || !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	if first.title != "Test notification" || first.body != "FoxTerm can show notifications." {
		t.Errorf("sent %+v", first)
	}
	if err := s.SendTest(t.Context()); err == nil {
		t.Error("a test was sent after closing")
	}
}

func TestSendTestReportsErrors(t *testing.T) {
	d := &fakeDesktop{sendErr: errors.New("turned off")}
	s := startNotifications(t, d)
	if err := s.SendTest(t.Context()); err == nil || err.Error() != "turned off" {
		t.Errorf("error = %v", err)
	}
	if got := s.Problem(); got != "turned off" {
		t.Errorf("problem = %q", got)
	}

	s = startNotifications(t, &fakeDesktop{startErr: errors.New("registry is locked")})
	if err := s.SendTest(t.Context()); err == nil || err.Error() != "registry is locked" {
		t.Errorf("error after a failed start = %v", err)
	}

	d = &fakeDesktop{hang: make(chan struct{}), entered: make(chan struct{}, 1)}
	s = startNotifications(t, d)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := s.SendTest(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error of a service that hangs = %v", err)
	}
	close(d.hang)
}

func TestSilenced(t *testing.T) {
	all := settings.Default().Notifications
	kinds := []notify.Kind{notify.NeedsPermission, notify.AsksQuestion, notify.WantsToSend, notify.HasFinished, notify.HasFailed}
	off := func(n settings.Notifications) (off []notify.Kind) {
		silent := notices.Silenced(n)
		for _, kind := range kinds {
			if silent[kind] {
				off = append(off, kind)
			}
		}
		return off
	}
	if got := off(all); got != nil {
		t.Errorf("off by default: %v", got)
	}
	for kind, change := range map[notify.Kind]func(*settings.Notifications){
		notify.NeedsPermission: func(n *settings.Notifications) { n.Permission = false },
		notify.AsksQuestion:    func(n *settings.Notifications) { n.Question = false },
		notify.WantsToSend:     func(n *settings.Notifications) { n.Send = false },
		notify.HasFinished:     func(n *settings.Notifications) { n.Finished = false },
		notify.HasFailed:       func(n *settings.Notifications) { n.Failed = false },
	} {
		n := all
		change(&n)
		if got := off(n); !slices.Equal(got, []notify.Kind{kind}) {
			t.Errorf("turning off %s turns off %v", kind, got)
		}
	}
	all.Enabled = false
	if got := off(all); !slices.Equal(got, kinds) {
		t.Errorf("the main switch turns off %v", got)
	}
}

// Turning the main switch off takes away what is shown, and keeps new notifications from coming.
func TestMainSwitchWithdraws(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	rules := notify.NewRules(s.notifier)
	i := markedSession(session.Permission)
	told(rules, i)
	// Otherwise, withdrawing would only take it out of the queue.
	eventually(t, func() bool { _, messages, _ := d.recorded(); return len(messages) == 1 })
	choices := settings.Default().Notifications
	choices.Enabled = false
	state := notify.State{Sessions: []session.Info{i}, Off: notices.Silenced(choices)}
	rules.Update(time.Now(), state)
	i.ID += "2"
	state.Sessions = append(state.Sessions, i)
	rules.Update(time.Now(), state)
	rules.Update(time.Now().Add(2*time.Second), state)
	_ = s.ServiceShutdown()
	calls, messages, _ := d.recorded()
	if len(messages) != 1 || !slices.Equal(calls, []string{"send " + messages[0].id, "withdraw " + messages[0].id}) {
		t.Errorf("calls = %v", calls)
	}
}

func TestSettingsAreAppliedAndKept(t *testing.T) {
	manager, err := sessions.NewManager(sessions.Config{Ports: local.Ports(agentcli.Config{}), Store: storage.At(filepath.Join(t.TempDir(), "projects.json"))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Shutdown)
	path := filepath.Join(t.TempDir(), "settings.json")
	prefs := loadSettings(localsettings.System(path))
	var told []bool
	// The window does not run, so it only keeps the colour.
	prefs.window, prefs.manager = &application.WebviewWindow{}, manager
	prefs.notifying = func(on bool) { told = append(told, on) }

	next := prefs.get()
	next.Notifications.Finished = false
	if _, err := prefs.Save(next); err != nil {
		t.Fatal(err)
	}
	next.Notifications.Enabled = false
	if _, err := prefs.Save(next); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(told, []bool{true, false}) || !reflect.DeepEqual(prefs.get().Notifications, next.Notifications) {
		t.Errorf("told %v, settings %+v", told, prefs.get().Notifications)
	}
	// As after a restart.
	if got := loadSettings(localsettings.System(path)).get().Notifications; !reflect.DeepEqual(got, next.Notifications) {
		t.Errorf("read back %+v", got)
	}
}

// A muted project is kept by its ID: it follows renames, stays muted after a restart, and is
// forgotten once the project is removed. Those of computers that have sent no projects stay.
func TestMutedProjectsFollowTheProjects(t *testing.T) {
	store := filepath.Join(t.TempDir(), "projects.json")
	open := func() *sessions.Manager {
		m, err := sessions.NewManager(sessions.Config{Ports: local.Ports(agentcli.Config{}), Store: storage.At(store)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Shutdown)
		return m
	}
	manager := open()
	create := func(name string) session.Project {
		p, err := manager.CreateProject(name, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	shop, blog := create("shop"), create("blog")

	path := filepath.Join(t.TempDir(), "settings.json")
	prefs := loadSettings(localsettings.System(path))
	told := 0
	prefs.changed = func() { told++ }
	far := settings.MutedProject{ID: "pc:one", Name: "api"}
	other := settings.MutedProject{ID: "laptop:one", Name: "web"}
	prefs.current.Notifications.Muted = []settings.MutedProject{{ID: shop.ID, Name: "shop"}, far, {ID: blog.ID, Name: "blog"}, other}

	// muted checks the list, both in the app and as after a restart, and how often the page was told.
	muted := func(times int, want ...settings.MutedProject) {
		t.Helper()
		if got := prefs.get().Notifications.Muted; !slices.Equal(got, want) {
			t.Errorf("muted %v, want %v", got, want)
		}
		if told != times {
			t.Errorf("told the page %d times, want %d", told, times)
		}
		if times > 0 {
			if got := loadSettings(localsettings.System(path)).get().Notifications.Muted; !slices.Equal(got, want) {
				t.Errorf("read back %v, want %v", got, want)
			}
		}
	}
	keepLocal := func() { prefs.keepMuted("", manager.Projects()) }

	manager = open() // as after a restart
	keepLocal()
	muted(0, settings.MutedProject{ID: shop.ID, Name: "shop"}, far, settings.MutedProject{ID: blog.ID, Name: "blog"}, other)

	before := prefs.get().Notifications.Muted
	if _, err := manager.RenameProject(shop.ID, "store"); err != nil {
		t.Fatal(err)
	}
	keepLocal()
	store2 := settings.MutedProject{ID: shop.ID, Name: "store"}
	muted(1, store2, far, settings.MutedProject{ID: blog.ID, Name: "blog"}, other)
	// Others may still read the old list.
	if before[0].Name != "shop" {
		t.Error("the old list was changed")
	}

	if err := manager.RemoveProject(blog.ID); err != nil {
		t.Fatal(err)
	}
	keepLocal()
	muted(2, store2, far, other)

	// Another computer sends its own IDs, without the one of the computer.
	prefs.keepMuted("pc", []session.Project{{ID: "one", Name: "server"}, {ID: "two", Name: "web"}})
	server := settings.MutedProject{ID: "pc:one", Name: "server"}
	muted(3, store2, server, other)
	prefs.keepMuted("pc", []session.Project{{ID: "two", Name: "web"}})
	muted(4, store2, other)
	// As when a computer is removed.
	prefs.keepMuted("laptop", nil)
	muted(5, store2)

	// The rules get them by ID.
	if got := notices.Muted(prefs.get().Notifications); !maps.Equal(got, map[string]bool{shop.ID: true}) {
		t.Errorf("rules get %v", got)
	}
}

// clickOpens clicks the notification with the ID, and returns what the page is told to show, if anything.
// The window has to come up in any case.
func clickOpens(t *testing.T, s *NotificationService, d *fakeDesktop, id string, sessions ...session.Info) *target {
	t.Helper()
	d.clicked(id)
	var shown *target
	raised := 0
	select {
	case got := <-s.notifier.clicked:
		s.notifier.open(got, sessions, func() { raised++ }, func(x target) { shown = &x })
	default:
		t.Fatal("the click was lost")
	}
	if raised != 1 {
		t.Errorf("the window was raised %d times", raised)
	}
	return shown
}

// sentIDs are the IDs of what went to the system, oldest first.
func sentIDs(t *testing.T, d *fakeDesktop, count int) []string {
	t.Helper()
	var messages []message
	eventually(t, func() bool { _, messages, _ = d.recorded(); return len(messages) >= count })
	var ids []string
	for _, m := range messages {
		ids = append(ids, m.id)
	}
	return ids
}

func TestClickOpensTheTerminal(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	rules := notify.NewRules(s.notifier)
	api := session.Info{ID: "1", ProjectID: "p", Project: "shop", Name: "api", Kind: session.Claude, Status: session.Permission}
	told(rules, api)
	id := sentIDs(t, d, 1)[0]
	opens := func(name string, sessions ...session.Info) {
		t.Helper()
		s.notifier.follow(sessions)
		got := clickOpens(t, s, d, id, sessions...)
		if got == nil || got.ProjectID != "p" || got.Name != name {
			t.Errorf("opens %+v, want %s", got, name)
		}
	}
	opens("api", api)

	// Renamed, also just before the click, without a change in between.
	api.Name = "server"
	if got := clickOpens(t, s, d, id, api); got == nil || got.Name != "server" {
		t.Errorf("after a rename, opens %+v", got)
	}

	// Reopened under the same name, and renamed after that.
	api.ID, api.Status = "2", session.Idle
	opens("server", api)
	api.Name = "backend"
	opens("backend", api)

	// Answered: the notification is gone, but an old one that is clicked still opens the terminal.
	rules.Update(time.Now(), notify.State{Sessions: []session.Info{api}})
	eventually(t, func() bool { calls, _, _ := d.recorded(); return slices.Contains(calls, "withdraw "+id) })
	opens("backend", api)

	// Closed: the page gets the name, and shows the project for it.
	opens("backend")
	// Another terminal that gets the name of a closed one is taken for it.
	api.ID = "3"
	opens("backend", api)

	// An ID from before the app was started again, a test notification, and a click that could not be
	// read only bring up the window.
	if err := s.SendTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, unknown := range []string{"from-an-earlier-run", sentIDs(t, d, 2)[1], ""} {
		if got := clickOpens(t, s, d, unknown, api); got != nil {
			t.Errorf("%q opens %+v", unknown, got)
		}
	}
}

func TestClickOnSeveralSessionsOnlyOpensTheWindow(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	rules := notify.NewRules(s.notifier)
	var sessions []session.Info
	for n := range 4 {
		sessions = append(sessions, session.Info{ID: fmt.Sprint(n), ProjectID: "p", Name: fmt.Sprint("t", n), Kind: session.Claude, Status: session.Permission})
	}
	told(rules, sessions[0])
	first := sentIDs(t, d, 1)[0]
	if got := clickOpens(t, s, d, first, sessions...); got == nil || got.Name != "t0" {
		t.Errorf("opens %+v", got)
	}
	// The shared notification takes over the ID of the first one.
	told(rules, sessions...)
	eventually(t, func() bool {
		_, messages, _ := d.recorded()
		return slices.ContainsFunc(messages, func(m message) bool { return m.title == "4 sessions need you" && m.id == first })
	})
	if got := clickOpens(t, s, d, first, sessions...); got != nil {
		t.Errorf("opens %+v for several sessions", got)
	}
}

// A chat with a bot is found by its ID. A terminal with the same name in the same project is something else.
func TestClickOnBot(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	rules := notify.NewRules(s.notifier)
	chat := session.Info{ID: "chat", ProjectID: "p", Bot: true, Name: "reviewer", Kind: session.Codex, Status: session.Permission, Waiting: []string{"Bash: npm test"}}
	terminal := session.Info{ID: "one", ProjectID: "p", Project: "shop", Name: "reviewer", Kind: session.Claude, Status: session.Idle}
	told(rules, chat, terminal)
	id := sentIDs(t, d, 1)[0]
	if _, messages, _ := d.recorded(); messages[0].title != "reviewer needs your permission" || !strings.HasPrefix(messages[0].body, "Codex") {
		t.Errorf("%+v", messages[0])
	}
	for _, now := range [][]session.Info{{chat, terminal}, {terminal}} {
		if got := clickOpens(t, s, d, id, now...); got == nil || got.Chat != "chat" || got.Name != "" || got.ProjectID != "" {
			t.Errorf("opens %+v", got)
		}
	}
}

// A click can come before the app looks for it, and must not hold up what reports it.
func TestClickNeverWaits(t *testing.T) {
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	d.clicked("a")
	d.clicked("b")
	if got := <-s.notifier.clicked; got != "a" {
		t.Errorf("clicked %q", got)
	}
}

// Opening a notification must never type into a terminal or answer its question. It gets nothing that
// could do that: open has the sessions as values, and two functions. This test keeps it so, for all that
// follows the terminals: only the service that the page calls may type and answer. The ones for wikis and
// for bots also have an answer, about a page that an agent wants to change and about what a bot asks for.
func TestClickCannotAnswer(t *testing.T) {
	const service, notifier = "sessions.go", "notifications.go"
	var names []string
	for _, folder := range []string{".", "../../bootstrap"} {
		entries, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
				names = append(names, filepath.Join(folder, e.Name()))
			}
		}
	}
	for _, file := range []string{service, notifier, "events.go", "app.go", filepath.Join("..", "..", "bootstrap", "app.go")} {
		if !slices.Contains(names, file) {
			t.Fatalf("%s is not there", file)
		}
	}
	for _, file := range names {
		if file == service {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			if x, ok := n.(*ast.SelectorExpr); ok {
				switch name := x.Sel.Name; {
				case file == "wiki.go" && name == "Answer" && fmt.Sprint(x.X) == "&{s wiki}":
				case file == "bots.go" && name == "Answer" && fmt.Sprint(x.X) == "&{s bots}":
				case name == "Input" || name == "Answer" || name == "Confirm" && fmt.Sprint(x.X) != "session":
					t.Errorf("%s uses %v.%s", file, x.X, name)
				case file == notifier && name == "Manager":
					t.Errorf("%s has the manager of the terminals", file)
				}
			}
			return true
		})
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
	}
}

// fakeDaemon is a notification service on a bus of the test.
type fakeDaemon struct {
	mu     sync.Mutex
	calls  []notifyCall
	closed []uint32
	hang   chan struct{}
}

type notifyCall struct {
	App           string
	Replaces      uint32
	Icon          string
	Summary, Body string
	Actions       []string
	Hints         map[string]any
}

func (f *fakeDaemon) GetServerInformation() (string, string, string, string, *dbus.Error) {
	return "fake", "test", "1", "1.2", nil
}

func (f *fakeDaemon) GetCapabilities() ([]string, *dbus.Error) {
	return []string{"actions", "body", "body-markup"}, nil
}

func (f *fakeDaemon) Notify(app string, replaces uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	if f.hang != nil {
		<-f.hang
	}
	values := map[string]any{}
	for k, v := range hints {
		values[k] = v.Value()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, notifyCall{app, replaces, icon, summary, body, actions, values})
	return uint32(len(f.calls)), nil
}

func (f *fakeDaemon) CloseNotification(id uint32) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, id)
	return nil
}

func (f *fakeDaemon) recorded() ([]notifyCall, []uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls), slices.Clone(f.closed)
}

// startBus runs a session bus of its own, so that no test reaches the desktop.
func startBus(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "bus.conf")
	// Without <servicedir>, nothing can be started on this bus.
	err := os.WriteFile(config, []byte(`<busconfig><type>session</type><listen>unix:dir=`+dir+`</listen>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("dbus-daemon", "--config-file="+config, "--nofork", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(address)
}

func serveNotifications(t *testing.T, address string, f *fakeDaemon) *dbus.Conn {
	t.Helper()
	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Export(f, "/org/freedesktop/Notifications", "org.freedesktop.Notifications"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.RequestName("org.freedesktop.Notifications", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return conn
}

// TestWailsNotificationsOnLinux runs the real service of Wails against a bus and a notification service
// of the test.
func TestWailsNotificationsOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux uses D-Bus")
	}
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir) // Wails makes a folder there
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "absent"))
	application.New(application.Options{Name: title})
	start := func() *NotificationService { return startNotifications(t, wailsDesktop{notifications.New()}) }

	// Without a session bus, the app still opens, and the UI can say why nothing is shown.
	s := start()
	if got := s.Problem(); !strings.HasPrefix(got, "no D-Bus session bus: ") {
		t.Errorf("problem without a bus = %q", got)
	}
	s.notifier.Send(notify.Notification{ID: "a", Count: 4})
	if err := s.SendTest(t.Context()); err == nil {
		t.Error("a test without a bus reports no error")
	}
	_ = s.ServiceShutdown()

	address := startBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	s = start()
	if got := s.Problem(); !strings.HasPrefix(got, "no notification service: ") {
		t.Errorf("problem without a notification service = %q", got)
	}
	if err := s.SendTest(t.Context()); err == nil {
		t.Error("a test without a notification service reports no error")
	} else {
		t.Log("test without a notification service:", err)
	}
	_ = s.ServiceShutdown()

	daemon := &fakeDaemon{}
	bus := serveNotifications(t, address, daemon)
	s = start()
	if got := s.Problem(); got != "" {
		t.Errorf("problem = %q", got)
	}
	rules := notify.NewRules(s.notifier)
	i := markedSession(session.Permission)
	told(rules, i)
	eventually(t, func() bool { calls, _ := daemon.recorded(); return len(calls) == 1 })
	calls, _ := daemon.recorded()
	c := calls[0]
	if c.App != title || c.Summary != "online-shop/api needs your permission" || c.Body != "Claude Code" || c.Icon != "" || c.Replaces != 0 {
		t.Errorf("sent %+v", c)
	}
	// No data of the app goes with it, and it makes no sound.
	if keys := slices.Sorted(maps.Keys(c.Hints)); !slices.Equal(keys, []string{"suppress-sound", "x-notification-id"}) || c.Hints["suppress-sound"] != true {
		t.Errorf("hints = %v", c.Hints)
	}
	if data := fmt.Sprintf("%#v", c); strings.Contains(data, marker) {
		t.Errorf("tells too much: %s", data)
	}

	i.Status = session.Working
	answered := time.Now()
	rules.Update(answered, notify.State{Sessions: []session.Info{i}})
	eventually(t, func() bool { _, closed := daemon.recorded(); return slices.Equal(closed, []uint32{1}) })
	if took := time.Since(answered); took > 2*time.Second {
		t.Errorf("withdrawn after %v", took)
	}

	// The test notification goes out the same way.
	if err := s.SendTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	calls, _ = daemon.recorded()
	if len(calls) != 2 || calls[1].Summary != "Test notification" || calls[1].Replaces != 0 || calls[1].Hints["suppress-sound"] != true {
		t.Errorf("sent %+v", calls[1:])
	}
	s.notifier.withdrawTest()
	eventually(t, func() bool { _, closed := daemon.recorded(); return slices.Equal(closed, []uint32{1, 2}) })

	// With details and sound, the command is in the body, and a sound is asked for instead of suppressed.
	choose(s, true, true)
	s.notifier.Send(notify.Notification{ID: "c", Count: 1, Kind: notify.NeedsPermission, Session: session.Info{
		Project: "online-shop", Name: "api", Kind: session.Claude, Waiting: []string{"Bash a <b> & c"},
	}})
	if err := s.SendTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	calls, _ = daemon.recorded()
	if len(calls) != 4 || calls[2].Body != "Claude Code: Bash a ‹b› ＆ c" {
		t.Fatalf("sent %+v", calls[2:])
	}
	for _, c := range calls[2:] {
		if keys := slices.Sorted(maps.Keys(c.Hints)); !slices.Equal(keys, []string{"sound-name", "x-notification-id"}) || c.Hints["sound-name"] != linuxSound {
			t.Errorf("hints = %v", c.Hints)
		}
	}

	// A click arrives with the ID of the notification, and only once, although GNOME reports it twice.
	// What was sent through the daemon last has the highest number.
	if err := s.SendTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	calls, _ = daemon.recorded()
	for range 2 {
		if err := bus.Emit("/org/freedesktop/Notifications", "org.freedesktop.Notifications.ActionInvoked", uint32(len(calls)), "default"); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case id := <-s.notifier.clicked:
		if id != s.notifier.testID {
			t.Errorf("clicked %q, sent %q", id, s.notifier.testID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the click did not arrive")
	}
	select {
	case id := <-s.notifier.clicked:
		t.Errorf("clicked again: %q", id)
	case <-time.After(200 * time.Millisecond):
	}
	_ = s.ServiceShutdown()

	// A notification service that does not answer does not keep the app open.
	address = startBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	hanging := &fakeDaemon{hang: make(chan struct{})}
	serveNotifications(t, address, hanging)
	s = start()
	// The next run of this test uses the same service of Wails, so this one has to end first.
	defer func() {
		close(hanging.hang)
		<-s.notifier.done
	}()
	s.notifier.Send(notify.Notification{ID: "b", Count: 4})
	time.Sleep(100 * time.Millisecond)
	closing := time.Now()
	_ = s.ServiceShutdown()
	if took := time.Since(closing); took > stopWait+time.Second {
		t.Errorf("closing took %v", took)
	}
}
