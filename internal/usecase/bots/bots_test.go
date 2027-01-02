package bots

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
)

// world is all that the service needs, in memory.
type world struct {
	t  *testing.T
	mu sync.Mutex
	// body is the file with the bots, and chats are the ones with what was said.
	body     []byte
	aside    bool
	full     error
	chats    map[string][]bot.Item
	projects []session.Project
	locked   error
	// programs are the ones that were started, and refuse is why none can be.
	programs []*program
	refuse   error
	s        *Service

	// These are for the tests with a server.
	cloud *cloud
	name  string
	homes map[string]string
	work  bot.Work
}

type program struct {
	w      *world
	pid    int
	launch bot.Launch
	tell   func(bot.Event)
	sent   []string
	// answers has what the user has decided.
	answers     map[string]bool
	interrupted int
	ended       string
	once        sync.Once
}

func (w *world) Read() ([]byte, error) {
	if w.body == nil {
		return nil, fs.ErrNotExist
	}
	return w.body, nil
}
func (w *world) Write(b []byte) error {
	if w.full == nil {
		w.body = slices.Clone(b)
	}
	return w.full
}
func (w *world) SetAside() (string, error) { w.aside = true; return "aside", nil }

func (w *world) Load(id string) ([]bot.Item, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.chats[id]), nil
}

func (w *world) Save(id string, items []bot.Item) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.chats[id] = nil
	for _, i := range items {
		if i.Request != nil {
			r := *i.Request
			i.Request = &r
		}
		if i.Tool != nil {
			t := *i.Tool
			i.Tool = &t
		}
		w.chats[id] = append(w.chats[id], i)
	}
	return nil
}

func (w *world) Delete(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.chats, id)
	return nil
}
func (w *world) Folder(id string) (string, error) { return "/own/" + id, nil }

func (w *world) Check(path string) error {
	if strings.Contains(path, "missing") {
		return errors.New("no folder")
	}
	return nil
}
func (w *world) Gone(string) bool                    { return false }
func (w *world) Resolve(path string) (string, error) { return path, nil }

func (w *world) Start(l bot.Launch, tell func(bot.Event)) (bot.Process, error) {
	if w.refuse != nil {
		return nil, w.refuse
	}
	p := &program{w: w, pid: 1000 + len(w.programs), launch: l, tell: tell, answers: map[string]bool{}}
	w.programs = append(w.programs, p)
	return p, nil
}

func (p *program) Pid() int                     { return p.pid }
func (p *program) Send(text string)             { p.sent = append(p.sent, text) }
func (p *program) Answer(id string, allow bool) { p.answers[id] = allow }
func (p *program) Interrupt()                   { p.interrupted++ }
func (p *program) Close()                       { p.exit("closed") }
func (p *program) Kill()                        { p.exit("killed") }
func (p *program) exit(how string) {
	p.once.Do(func() {
		p.ended = how
		go p.tell(bot.Exited{})
	})
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, chats: map[string][]bot.Item{}, projects: []session.Project{{ID: "p", Name: "shop", Path: "/shop"}}}
	w.open()
	return w
}

// open starts FoxTerm again, with what was saved.
func (w *world) open() {
	cfg := Config{
		File: w, Chats: w, Runner: w, Folders: w, Locked: func() error { return w.locked },
		Projects: func() []session.Project {
			// As in the manager, whose lock somebody may hold who calls ProjectRemoved.
			for n := 0; !w.s.mu.TryLock(); n++ { // another one may have it for a moment
				if n > 100 {
					panic("the projects were asked for with the lock held")
				}
				time.Sleep(time.Millisecond)
			}
			defer w.s.mu.Unlock()
			return w.projects
		},
		Options:  func() session.Options { return session.Options{Claude: "claude", Codex: "codex"} },
		OnChange: func() {}, OnChat: func() {},
		Stop: 50 * time.Millisecond, Idle: 50 * time.Millisecond, Save: time.Millisecond,
	}
	if w.cloud != nil {
		cfg.Call, cfg.Computer, cfg.Home, cfg.Work = w.cloud.call, w.name, func(p string) string { return w.homes[p] }, func(string) bot.Work { return w.work }
		cfg.Push, cfg.Beat, cfg.Wait = 10*time.Millisecond, 50*time.Millisecond, 5*time.Millisecond
	}
	if w.s != nil {
		w.s.exchanging.Lock() // what the closed one still sends reads w.s
		w.s.exchanging.Unlock()
	}
	w.s = New(cfg)
	w.t.Cleanup(w.s.Close)
}

func must[T any](v T, err error) func(t *testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func (w *world) bot(name string) string {
	w.t.Helper()
	return must(w.s.Create(bot.Profile{Name: name, Kind: session.Claude, Mode: bot.Strict, Role: "Be " + name}))(w.t)
}

// say sends a message, and returns the chat with its program.
func (w *world) say(m bot.Message) (string, *program) {
	w.t.Helper()
	if m.Text == "" {
		m.Text = "Hi"
	}
	id := must(w.s.Send(m))(w.t)
	return id, w.programs[len(w.programs)-1]
}

func (w *world) view(chat string) bot.ChatView {
	w.t.Helper()
	for _, b := range w.s.Overview().Bots {
		for _, c := range b.Chats {
			if c.ID == chat {
				return c
			}
		}
	}
	w.t.Fatalf("no chat %s", chat)
	return bot.ChatView{}
}

// lines describes a chat in short.
func (w *world) lines(chat string) string {
	w.t.Helper()
	var out []string
	for _, i := range must(w.s.Open(chat))(w.t).Items {
		line := string(i.Kind) + " " + i.Text
		if i.Tool != nil {
			line += i.Tool.Detail + " " + string(i.Tool.State)
		}
		if i.Request != nil {
			line += i.Request.Text + " " + string(i.Request.State)
		}
		out = append(out, strings.ReplaceAll(strings.TrimSpace(line+" "+string(i.Why)), "  ", " "))
	}
	return strings.Join(out, "; ")
}

func (w *world) wait(what string, ok func() bool) {
	w.t.Helper()
	for range 400 {
		w.s.mu.Lock()
		done := ok()
		w.s.mu.Unlock()
		if done {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	w.t.Fatalf("timed out: %s", what)
}

var ls = bot.Wants{ID: "1", Tool: "1", Request: bot.Request{Action: bot.Command, Text: "ls", Complete: true}}

func TestChat(t *testing.T) {
	w := newWorld(t)
	b := w.bot("reviewer")
	chat, p := w.say(bot.Message{BotID: b, Text: "  Look at\nauth.go "})
	if p.launch.Folder != "/own/"+b || p.launch.Mode != bot.Strict || p.launch.Program != "claude" || !strings.Contains(p.launch.Instructions, "Be reviewer") {
		t.Errorf("%+v", p.launch)
	}
	if v := w.view(chat); v.Status != bot.Working || v.Title != "Look at" || v.Since.IsZero() {
		t.Errorf("%+v", v)
	}
	if _, err := w.s.Send(bot.Message{BotID: b, ChatID: chat, Text: "And now?"}); err == nil {
		t.Error("sent while it works")
	}
	p.tell(bot.Started{Conversation: "c"})
	p.tell(bot.Wrote{ID: "1", Text: "I "})
	p.tell(bot.Wrote{ID: "1", Text: "look"})
	p.tell(bot.Tooled{ID: "1", Tool: bot.Tool{Detail: "auth.go", State: bot.Running}})
	p.tell(bot.Tooled{ID: "1", Tool: bot.Tool{Detail: "auth.go", State: bot.Done}})
	p.tell(bot.Finished{ID: "2", Text: "## Fine"})
	p.tell(bot.Ended{})
	if v := w.view(chat); v.Status != bot.Idle || v.Preview != "Fine" || !v.Unread || v.Failed || !v.Since.IsZero() {
		t.Errorf("%+v", v)
	}
	if got, want := w.lines(chat), "asked Look at\nauth.go; said I look; used auth.go done; said ## Fine"; got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	if w.view(chat).Unread {
		t.Error("still unread")
	}

	// The same program takes the next one.
	w.say(bot.Message{BotID: b, ChatID: chat, Text: "Thanks"})
	if len(w.programs) != 1 || !slices.Equal(p.sent, []string{"Look at\nauth.go", "Thanks"}) {
		t.Errorf("%d programs, %q", len(w.programs), p.sent)
	}
	p.tell(bot.Ended{})
	w.wait("the program is closed after a while", func() bool { return p.ended == "closed" })
	_, p = w.say(bot.Message{BotID: b, ChatID: chat})
	if len(w.programs) != 2 || p.launch.Conversation != "c" || p.launch.Told != p.launch.Instructions {
		t.Errorf("%+v", p.launch)
	}
}

func TestAnswers(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	chat, p := w.say(bot.Message{BotID: b})
	ask := func(id string) int {
		t.Helper()
		e := ls
		e.ID, e.Tool = id, id
		p.tell(bot.Tooled{ID: id, Tool: bot.Tool{Detail: "ls", State: bot.Running}})
		p.tell(e)
		if v := w.view(chat); v.Status != bot.Asking || v.Request == nil || v.Request.Text != "ls" {
			t.Errorf("%+v", v)
		}
		items := must(w.s.Open(chat))(t).Items
		return items[len(items)-1].ID
	}
	item := ask("1")
	w.locked = errors.New("locked")
	if err := w.s.Answer(chat, item, true); err == nil || len(p.answers) != 0 {
		t.Error("answered while FoxTerm is locked")
	}
	w.locked = nil
	if err := w.s.Answer(chat, item, false); err != nil {
		t.Error(err)
	}
	if err := w.s.Answer(chat, item, true); err == nil {
		t.Error("answered twice")
	}
	p.tell(bot.Tooled{ID: "1", Tool: bot.Tool{Detail: "ls", State: bot.Failed}})
	if w.view(chat).Status != bot.Working {
		t.Error("still asks")
	}
	if err := w.s.Answer(chat, ask("2"), true); err != nil {
		t.Error(err)
	}
	if !maps.Equal(p.answers, map[string]bool{"1": false, "2": true}) {
		t.Errorf("%v", p.answers)
	}

	// What FoxTerm does not understand can only be denied.
	p.tell(bot.Wants{ID: "3", Request: bot.Request{Name: "x"}})
	items := must(w.s.Open(chat))(t).Items
	odd := items[len(items)-1].ID
	if err := w.s.Answer(chat, odd, true); err == nil || w.view(chat).Status != bot.Asking {
		t.Error("allowed what nobody could read")
	}
	if err := w.s.Answer(chat, odd, false); err != nil {
		t.Error(err)
	}
	for _, id := range []int{0, 1, 99} {
		if err := w.s.Answer(chat, id, true); err == nil {
			t.Errorf("answered item %d", id)
		}
	}

	// A request that was taken back, and one that is open at the end, were not allowed.
	item = ask("4")
	p.tell(bot.Withdrawn{ID: "4"})
	if err := w.s.Answer(chat, item, true); err == nil || w.view(chat).Status != bot.Working {
		t.Error("answered what was taken back")
	}
	ask("5")
	p.tell(bot.Ended{})
	want := "asked Hi; used ls denied; permission ls refused; used ls stopped; permission ls allowed; permission refused; " +
		"used ls stopped; permission ls expired; used ls stopped; permission ls expired"
	if got := w.lines(chat); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

func TestClosingAllowsNothing(t *testing.T) {
	w := newWorld(t)
	chat, p := w.say(bot.Message{BotID: w.bot("tester")})
	p.tell(ls)
	w.s.Close()
	if p.ended != "killed" || len(p.answers) != 0 {
		t.Errorf("%s, %v", p.ended, p.answers)
	}
	if _, err := w.s.Send(bot.Message{ChatID: chat, Text: "Hi"}); err == nil {
		t.Error("sent while FoxTerm closes")
	}
	w.open()
	if got := w.lines(chat); got != "asked Hi; permission ls expired; note stopped" {
		t.Error(got)
	}
	// After a crash, the file still has it open.
	w.chats[chat][1].Request.State = bot.Open
	w.open()
	if got := w.lines(chat); got != "asked Hi; permission ls expired; note stopped" {
		t.Error(got)
	}
}

func TestQueue(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	var chats []string
	for i := range bot.MaxWorking + 2 {
		id, _ := w.say(bot.Message{BotID: b, Text: fmt.Sprint(i)})
		chats = append(chats, id)
	}
	if len(w.programs) != bot.MaxWorking || w.view(chats[4]).Status != bot.Queued || w.view(chats[5]).Status != bot.Queued {
		t.Fatalf("%d programs", len(w.programs))
	}
	// One that asks still counts.
	w.programs[0].tell(ls)
	if w.view(chats[4]).Status != bot.Queued {
		t.Error("began while four others work")
	}
	if err := w.s.Stop(chats[4]); err != nil || w.view(chats[4]).Status != bot.Idle {
		t.Errorf("still waits: %v", err)
	}
	w.programs[1].tell(bot.Ended{})
	if w.view(chats[5]).Status != bot.Working || len(w.programs) != 5 || w.programs[1].ended != "closed" {
		t.Errorf("%d programs, %q", len(w.programs), w.programs[1].ended)
	}
	if got := w.programs[4].sent; !slices.Equal(got, []string{"5"}) {
		t.Errorf("%q", got)
	}
}

func TestStop(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	chat, p := w.say(bot.Message{BotID: b})
	w.locked = errors.New("locked")
	for range 2 {
		if err := w.s.Stop(chat); err != nil {
			t.Error(err)
		}
	}
	w.locked = nil
	if p.interrupted != 1 {
		t.Errorf("interrupted %d times", p.interrupted)
	}
	p.tell(bot.Ended{Why: &bot.Failure{Reason: bot.ReasonOther, Text: "aborted"}})
	if v := w.view(chat); v.Status != bot.Idle || v.Failed || v.Unread {
		t.Errorf("%+v", v)
	}
	// One that does not listen is ended.
	w.say(bot.Message{BotID: b, ChatID: chat})
	if err := w.s.Stop(chat); err != nil {
		t.Error(err)
	}
	w.wait("the program is killed", func() bool { return p.ended == "killed" })
	p.tell(bot.Wrote{ID: "9", Text: "too late"})
	if got := w.lines(chat); got != "asked Hi; note stopped; asked Hi; note stopped" {
		t.Error(got)
	}
	// It does nothing when there is nothing to stop.
	if err := w.s.Stop(chat); err != nil || w.view(chat).Status != bot.Idle {
		t.Error(err)
	}
}

func TestFailures(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	w.refuse = &bot.Failure{Reason: bot.ReasonMissing, Text: "no claude"}
	chat := must(w.s.Send(bot.Message{BotID: b, Text: "Hi"}))(t)
	if got := w.lines(chat); got != "asked Hi; note no claude missing" || !w.view(chat).Failed {
		t.Error(got)
	}
	w.refuse = nil
	for range 2 { // the second click does nothing
		if err := w.s.Retry(chat); err != nil {
			t.Error(err)
		}
	}
	p := w.programs[0]
	if len(w.programs) != 1 || !slices.Equal(p.sent, []string{"Hi"}) || w.view(chat).Failed {
		t.Errorf("%d programs, %q", len(w.programs), p.sent)
	}
	p.tell(bot.Started{Conversation: "c"})
	p.once.Do(func() {}) // it ends by itself
	p.tell(bot.Exited{Why: &bot.Failure{Reason: bot.ReasonOther, Text: "it broke"}})
	if err := w.s.Retry(chat); err != nil || len(w.programs) != 2 || w.programs[1].launch.Conversation != "c" {
		t.Errorf("%v, %d programs", err, len(w.programs))
	}
	w.programs[1].tell(bot.Ended{Why: &bot.Failure{Reason: bot.ReasonLimit, Text: "limit"}})
	if got := w.lines(chat); got != "asked Hi; note no claude missing; note it broke other; note limit limit" {
		t.Error(got)
	}
	if w.programs[1].ended != "closed" {
		t.Error("a program that may not take messages is kept")
	}
}

func TestEdit(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	w.bot("docs")
	chat, p := w.say(bot.Message{BotID: b})
	p.tell(bot.Started{Conversation: "c"})
	edit := func(change func(*bot.Profile)) error {
		profile := w.s.Overview().Bots[0].Profile
		change(&profile)
		return w.s.Edit(b, profile)
	}
	if edit(func(p *bot.Profile) { p.Name = "docs" }) == nil || edit(func(p *bot.Profile) { p.Kind = session.Codex }) == nil {
		t.Error("changed to a name or a CLI that it cannot have")
	}
	if err := edit(func(p *bot.Profile) { p.Role, p.Mode = "Be kind", bot.Edits }); err != nil {
		t.Fatal(err)
	}
	p.tell(bot.Ended{})
	_, p = w.say(bot.Message{BotID: b, ChatID: chat})
	if len(w.programs) != 2 || w.programs[0].ended != "closed" || p.launch.Mode != bot.Edits ||
		!strings.Contains(p.launch.Instructions, "Be kind") || !strings.Contains(p.launch.Told, "Be tester") || p.launch.Conversation != "c" {
		t.Errorf("%+v", p.launch)
	}
	if _, err := w.s.Create(bot.Profile{Name: "docs", Kind: session.Claude, Mode: bot.Strict}); err == nil {
		t.Error("two with the same name")
	}
}

func TestProjects(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	in := bot.Message{BotID: b, ProjectID: "p", Text: "Hi"}
	if _, err := w.s.Send(in); err == nil || len(w.programs) != 0 {
		t.Error("works in a folder that the user does not trust")
	}
	if len(w.s.Overview().Bots[0].Chats) != 0 {
		t.Error("there is a chat without a message")
	}
	if w.s.Trust("other") == nil {
		t.Error("trusts a project that does not exist")
	}
	if err := w.s.Trust("p"); err != nil || !slices.Equal(w.s.Overview().Trusted, []string{"p"}) {
		t.Error(err)
	}
	w.open()
	chat, p := w.say(in)
	if p.launch.Folder != "/shop" {
		t.Errorf("%+v", p.launch)
	}
	if a, ok := w.s.AgentOf([]int{5, p.pid}); !ok || a.Name != "tester" || a.Project == nil || a.Project.ID != "p" {
		t.Errorf("%+v, %t", a, ok)
	}
	if _, ok := w.s.AgentOf([]int{5}); ok {
		t.Error("knows a process that is not its own")
	}
	_, own := w.say(bot.Message{BotID: b})
	if a, ok := w.s.AgentOf([]int{own.pid}); !ok || a.Project != nil {
		t.Errorf("%+v, %t", a, ok)
	}
	p.tell(bot.Ended{})

	w.projects[0].Path = "/elsewhere"
	if v := w.view(chat); v.Closed != bot.ProjectMoved || len(w.s.Overview().Trusted) != 0 {
		t.Errorf("%+v", v)
	}
	if _, err := w.s.Send(bot.Message{BotID: b, ChatID: chat, Text: "Hi"}); err == nil {
		t.Error("works in the old folder")
	}
	if _, err := w.s.Send(in); err == nil {
		t.Error("trusts the new folder too")
	}
	w.projects[0].Path = "/shop"
	w.say(bot.Message{BotID: b, ChatID: chat})
	w.projects = nil
	w.s.ProjectRemoved("p")
	if v := w.view(chat); v.Closed != bot.ProjectRemoved || v.Status != bot.Idle || p.ended != "killed" {
		t.Errorf("%+v, %q", v, p.ended)
	}
	if got := w.lines(chat); got != "asked Hi; asked Hi; note stopped" {
		t.Error(got)
	}
}

func TestDelete(t *testing.T) {
	w := newWorld(t)
	b, other := w.bot("tester"), w.bot("docs")
	one, p := w.say(bot.Message{BotID: b})
	two, _ := w.say(bot.Message{BotID: b})
	kept, _ := w.say(bot.Message{BotID: other})
	if err := w.s.DeleteChat(two); err != nil || len(w.s.Overview().Bots[0].Chats) != 1 {
		t.Error(err)
	}
	if err := w.s.Delete(b); err != nil || p.ended != "killed" {
		t.Errorf("%v, %q", err, p.ended)
	}
	p.tell(bot.Wrote{ID: "1", Text: "Hello?"})
	time.Sleep(20 * time.Millisecond) // as long as it takes to save something
	if _, err := w.s.Open(one); err == nil {
		t.Error("still opens")
	}
	w.mu.Lock()
	if got := slices.Collect(maps.Keys(w.chats)); !slices.Equal(got, []string{kept}) {
		t.Errorf("%q", got)
	}
	w.mu.Unlock()
	w.open()
	if o := w.s.Overview(); len(o.Bots) != 1 || o.Bots[0].Name != "docs" || len(o.Bots[0].Chats) != 1 {
		t.Errorf("%+v", o)
	}
}

// Notifications see the chats like terminals.
func TestSessions(t *testing.T) {
	w := newWorld(t)
	b := w.bot("reviewer")
	one := func() session.Info {
		t.Helper()
		list := w.s.Sessions()
		if len(list) != 1 || !list[0].Bot || list[0].Address() != "reviewer" {
			t.Fatalf("%+v", list)
		}
		return list[0]
	}
	chat, p := w.say(bot.Message{BotID: b, Text: "Hi"})
	if i := one(); i.ID != chat || i.Status != session.Working || i.Turn != nil || w.s.Waiting() != 0 || !w.s.Busy() {
		t.Errorf("%+v", i)
	}
	p.tell(bot.Wants{ID: "r", Request: bot.Request{Name: "Bash", Text: "npm test", Complete: true}})
	if i := one(); i.Status != session.Permission || !slices.Equal(i.Waiting, []string{"Bash: npm test"}) || w.s.Waiting() != 1 || !w.s.Busy() {
		t.Errorf("%+v", i)
	}
	p.tell(bot.Withdrawn{ID: "r"})
	p.tell(bot.Finished{ID: "1", Text: "Hello"})
	p.tell(bot.Ended{})
	if i := one(); i.Status != session.Idle || i.Turn == nil || i.Turn.Number != 1 || i.Turn.End != session.TurnFinished || i.Turn.Started.IsZero() || i.LastMessage != "Hello" || w.s.Waiting() != 0 || w.s.Busy() {
		t.Errorf("%+v", i)
	}
	for _, c := range []struct {
		why  bot.Reason
		want session.TurnEnd
	}{{bot.ReasonLimit, session.TurnFailed}, {bot.ReasonStopped, session.TurnInterrupted}} {
		_, p = w.say(bot.Message{BotID: b, ChatID: chat, Text: "Again"})
		before := one().Turn.Number
		p.tell(bot.Ended{Why: &bot.Failure{Reason: c.why}})
		if i := one(); i.Turn.Number != before+1 || i.Turn.End != c.want {
			t.Errorf("%s: %+v", c.why, i.Turn)
		}
	}
}

func TestUpdates(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	chat, p := w.say(bot.Message{BotID: b})
	p.tell(bot.Wrote{ID: "1", Text: "a"})
	if _, ok := w.s.Update(); ok {
		t.Error("an update for a chat that is not open")
	}
	page := must(w.s.Open(chat))(t)
	if _, ok := w.s.Update(); ok || len(page.Items) != 2 {
		t.Errorf("%+v", page)
	}
	tool := bot.Tool{State: bot.Done}
	tool.SetOutput("long")
	p.tell(bot.Wrote{ID: "1", Text: "b"})
	p.tell(bot.Tooled{ID: "1", Tool: tool})
	u, ok := w.s.Update()
	if !ok || u.Seq != page.Seq+1 || u.Chat != chat || len(u.Items) != 2 || u.Items[0].Text != "ab" {
		t.Fatalf("%+v", u)
	}
	if got := u.Items[1].Tool; got.Output != "" || !got.HasOutput {
		t.Errorf("%+v", got)
	}
	if text, err := w.s.Output(chat, u.Items[1].ID); text != "long" || err != nil {
		t.Errorf("%q, %v", text, err)
	}
	// One that the window looks at is not unread.
	p.tell(bot.Ended{})
	if w.view(chat).Unread {
		t.Error("unread")
	}
	if u, ok := w.s.Update(); ok {
		t.Errorf("%+v", u)
	}
	if page := must(w.s.Open(""))(t); page.Chat != "" || len(page.Items) != 0 {
		t.Errorf("%+v", page)
	}
}

func TestBackgroundWork(t *testing.T) {
	w := newWorld(t)
	chat, p := w.say(bot.Message{BotID: w.bot("tester")})
	p.tell(bot.Ended{})
	p.tell(bot.Tooled{ID: "late", Tool: bot.Tool{State: bot.Done}})
	p.tell(bot.Declined{What: "x"})
	if w.view(chat).Status != bot.Idle {
		t.Error("works forever")
	}
	p.tell(bot.Wrote{ID: "1", Text: "The server has stopped."})
	if w.view(chat).Status != bot.Working {
		t.Error("does not work")
	}
	p.tell(bot.Ended{})
	if w.view(chat).Status != bot.Idle {
		t.Error("still works")
	}
}

func TestLocked(t *testing.T) {
	w := newWorld(t)
	b := w.bot("tester")
	chat, _ := w.say(bot.Message{BotID: b})
	w.locked = errors.New("locked")
	_, e1 := w.s.Create(bot.Profile{Name: "x", Kind: session.Claude, Mode: bot.Strict})
	_, e2 := w.s.Send(bot.Message{BotID: b, Text: "Hi"})
	_, e3 := w.s.Open(chat)
	_, e4 := w.s.Output(chat, 1)
	for i, err := range []error{e1, e2, e3, e4, w.s.Edit(b, bot.Profile{}), w.s.Delete(b), w.s.DeleteChat(chat), w.s.Trust("p"), w.s.Retry(chat), w.s.Answer(chat, 1, true)} {
		if !errors.Is(err, w.locked) {
			t.Errorf("%d: %v", i, err)
		}
	}
}

// The app can tell it about projects before it has been made.
func TestBeforeThereIsOne(t *testing.T) {
	var s *Service
	s.ProjectRemoved("p")
	s.Close()
	if _, ok := s.AgentOf([]int{1}); ok {
		t.Error("knows an agent")
	}
	if _, ok := s.Update(); ok || len(s.Overview().Bots) != 0 || s.Sessions() != nil || s.Waiting() != 0 || s.Busy() {
		t.Error("has something")
	}
}

func TestFile(t *testing.T) {
	w := newWorld(t)
	w.bot("tester")
	w.full = errors.New("full")
	if _, err := w.s.Create(bot.Profile{Name: "docs", Kind: session.Claude, Mode: bot.Strict}); err == nil || len(w.s.Overview().Bots) != 1 {
		t.Errorf("%v", err)
	}
	w.full = nil
	// Someone has edited the file.
	w.body = []byte(strings.Replace(string(w.body), `"mode": "manual"`, `"mode": "auto"`, 1))
	w.open()
	if n := len(w.s.Overview().Bots); n != 0 {
		t.Errorf("%d bots with a mode that they cannot have", n)
	}
	w.body = []byte("{")
	w.open()
	if !w.aside || len(w.s.Overview().Bots) != 0 {
		t.Error("the damaged file was not kept")
	}
	w.bot("new")
}

// Not even the error of a real file system may look like a bot that works.
func TestMissingFolder(t *testing.T) {
	w := newWorld(t)
	w.projects = append(w.projects, session.Project{ID: "m", Path: filepath.Join(os.TempDir(), "missing")})
	b := w.bot("tester")
	if err := w.s.Trust("m"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.Send(bot.Message{BotID: b, ProjectID: "m", Text: "Hi"}); err == nil || len(w.s.Overview().Bots[0].Chats) != 0 {
		t.Errorf("%v", err)
	}
}
