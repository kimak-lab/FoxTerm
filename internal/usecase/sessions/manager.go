// Package sessions manages projects and their terminals: interactive AI CLI sessions or shells inside a PTY.
package sessions

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/domain/store"
)

const (
	defaultCols, defaultRows = 140, 45

	// Delay between the text and Enter, so that the program can finish processing the paste.
	pasteDelay = 300 * time.Millisecond
	// Local slash commands trigger no events, so the wait is short.
	sendTimeout = 3 * time.Second
	keyDelay    = 200 * time.Millisecond
	killTimeout = 3 * time.Second
	// How long Submit waits for the user. MCP clients give up on calls that take much longer.
	confirmTimeout = 50 * time.Second
	// How long a viewer collects output before passing it on.
	flushDelay = 8 * time.Millisecond
	// Codex shows Ready for a moment before it starts its MCP servers.
	settleDelay = 500 * time.Millisecond
)

type Config struct {
	session.Options
	session.Ports
	// Store is the project list file. If nil, the list is not saved.
	Store store.File
	// StartTimeout limits the wait in WaitReady; it defaults to 15 seconds.
	StartTimeout time.Duration
	// OnChange is called whenever the list or a session's status changes.
	OnChange func()
	// OnAnswer is called when the user has answered an agent on another computer.
	OnAnswer func(i session.Info, ok bool)
	// OnControl is called when who has control of a terminal has changed, or has been asked for it, without
	// the lock of the Manager. It can be nil.
	OnControl func(session.ControlEvent)
	// MustConfirm reports whether agents have to ask the user in a project, although the user has turned that off. It is
	// called without the lock of the Manager, and can be nil.
	MustConfirm func(projectID string) bool
	// Browser gives the MCP server of the browser to an AI CLI session that is about to be opened, and
	// that the user allows to use one. It returns nothing for any other, and an error that says why one
	// that is allowed gets none; that one opens anyway. It is called without the lock of the Manager, so
	// it may call it, and it is never called for a session that an agent on another computer opened. It
	// can be nil.
	Browser func(session.Info) (*session.MCPServer, error)
	// Worktree returns the worktree of FoxTerm that has a folder, and whether the folder is where worktrees
	// are made. It is called with the lock of the Manager, so it must not call it. It can be nil.
	Worktree func(path string) (session.Worktree, bool)
	// OnMoved is called when a project has got another folder, without the lock of the Manager. It can be
	// nil.
	OnMoved func(projectID, from, to string)
	// OnProjectRemoved, if set, is told before OnChange, for what is kept by the ID of a project. name is the
	// name that the project had.
	OnProjectRemoved func(projectID, name string)
	// Locked returns why nobody may use the terminals now, or nil, see lock.go. It is called at any time, so it must not wait
	// for anything. It can be nil.
	Locked func() error
}

// submission is the progress of a request over MCP to press Enter.
type submission int

const (
	noSubmission submission = iota
	asking
	// submitted lasts until the program reacts. Local slash commands never do, so it is limited.
	submitted
	declined
)

type record struct {
	id      string
	project *project
	spec    spec

	// All empty for a terminal that has not been reopened yet.
	pty   session.Process
	term  *terminal
	input *queue
	exit  chan struct{}
	// hungUp means that FoxTerm has told the program to stop. It is only told once: a program can save its
	// state when it gets a hangup.
	hungUp atomic.Bool
	// browser is the server that the program was given, nil for none, and browserError why it got none
	// although it is allowed. Both are set when the program starts.
	browser      *session.MCPServer
	browserError string
	// sending serializes MCP input, so that two texts do not get mixed up.
	sending sync.Mutex
	// resizing keeps the sizes of the emulator and the program the same.
	resizing sync.Mutex

	// Guarded by Manager.mu.
	state session.State
	dead  bool
	// shown is the last status read from the terminal title.
	shown      session.Status
	submission submission
	confirmID  string
	typed      session.Typing
	changed    chan struct{}

	// draft is the text of an agent on another computer that was not sent yet. It is not in the
	// terminal. question is set while the user is asked about it.
	draft    string
	question *session.SendQuestion
	unsent   session.Unsent
	// written and refused mean that an agent has changed the draft, or tried to, since the last one ended.
	written, refused bool
	// leftover means that the input of the CLI may hold text that is not from the draft.
	leftover bool
	// entered is when Enter was last pressed, until the CLI takes the prompt. typedAfter means that
	// there was more input since then.
	entered    time.Time
	typedAfter bool
	// backslash means that the last thing typed is one, so that Enter makes a new line.
	// backslashes means that there was one since the CLI was last given a prompt.
	backslash, backslashes bool
	// While a draft is delivered, held collects what the user types.
	delivering bool
	held       []byte
	// sharedAsked means that someone waits for the shared draft to be sent, see SharedAsked.
	sharedAsked bool
	// hold is who has control of the typing, see control.go.
	hold hold

	// inbox has the messages of other agents that were not delivered yet, see messages.go. asked is the one that question is
	// about, and stays in it meanwhile. pumping means that something delivers them.
	inbox   []*message
	asked   *message
	pumping bool
	// lastFrom has the last message from each session, by its ID.
	lastFrom map[string]*message
	// chain is the one of the last message that was delivered, and 0 once the user sends something.
	chain int
}

type Manager struct {
	cfg      Config
	mu       sync.Mutex
	projects []*project
	sessions []*record
	closed   bool
	// held has the folders that are being removed.
	held []string

	// saving serializes file writes and guards stored.
	saving sync.Mutex
	stored []byte
}

// NewManager loads the saved project list without starting its terminals.
func NewManager(cfg Config) (*Manager, error) {
	if cfg.OnChange == nil {
		cfg.OnChange = func() {}
	}
	cfg.StartTimeout = cmp.Or(cfg.StartTimeout, 15*time.Second)
	m := &Manager{cfg: cfg}
	return m, m.load()
}

// Configure changes the options. Programs apply to terminals opened from now on, the rest also to
// terminals that are already open.
func (m *Manager) Configure(o session.Options) {
	m.mu.Lock()
	m.cfg.Options = o
	open := slices.Clone(m.sessions)
	m.mu.Unlock()
	// A program can be told about the new background, which waits for its input to be read. So
	// this must not hold Manager.mu.
	for _, s := range open {
		if s.term != nil {
			s.term.configure(o)
		}
	}
}

func (m *Manager) changed() {
	m.save()
	m.cfg.OnChange()
}

func (s *record) specLocked() spec {
	t := s.spec
	t.Conversation = s.state.Conversation()
	return t
}

func (m *Manager) infoLocked(s *record) session.Info {
	i := session.Info{
		ID: s.id, ProjectID: s.project.id, Project: s.project.name, Kind: s.spec.Kind, Name: s.spec.Name, Cwd: s.spec.Cwd,
		Status: s.state.Status(), SessionID: s.state.SessionID(), Resumable: s.state.Conversation() != "",
		LastMessage: s.state.LastMessage(), Error: s.state.Err(), Waiting: s.state.Waiting(),
		Origin: s.spec.Origin, ByAgent: s.spec.ByAgent, Unsent: s.unsent, BrowserError: s.browserError,
		Messages: len(s.inbox),
	}
	if s.term != nil {
		i.Controller = s.term.controlledBy()
	}
	if turn := s.state.Turn(); turn.Number > 0 {
		i.Turn = &turn
	}
	if w, _ := m.worktreeAt(s.spec.Cwd); w.ID != "" {
		i.Worktree = &w
	}
	if i.Status == session.Idle {
		switch s.submission {
		case asking:
			i.Status, i.ConfirmID = session.Confirm, s.confirmID
			if s.question != nil {
				q := *s.question
				q.Leftover = s.leftover
				i.Question = &q
			}
		case submitted:
			i.Status = session.Working
		case declined:
			i.Declined = true
		}
	}
	// A shell has no idle status. Its question does not end when the user types something else.
	if s.isAgentShell() && i.Status == session.Running {
		switch s.submission {
		case asking:
			i.Status, i.ConfirmID, i.Question = session.Confirm, s.confirmID, &session.SendQuestion{Text: s.question.Text}
		case declined:
			i.Declined = true
		}
	}
	if s.dead {
		i.Status, i.ConfirmID, i.Question, i.Waiting = session.Ended, "", nil, []string{}
	}
	return i
}

func (m *Manager) info(s *record) session.Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infoLocked(s)
}

// changedLocked notifies everyone waiting on the session.
func (s *record) changedLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// update changes one session, then notifies everyone waiting on it.
func (m *Manager) update(s *record, fn func()) {
	m.mu.Lock()
	fn()
	s.changedLocked()
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) find(match func(*record) bool) *record {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.sessions, match); i >= 0 {
		return m.sessions[i]
	}
	return nil
}

// byName finds an AI CLI session for MCP. Shells are deliberately not visible here.
func (m *Manager) byName(address string) (*record, error) {
	project, name, _ := strings.Cut(address, "/")
	if s := m.find(func(s *record) bool {
		return s.spec.Kind.IsAgent() && s.project.name == project && s.spec.Name == name
	}); s != nil {
		return s, nil
	}
	return nil, errNoSession(address)
}

// Session returns a session for MCP by its full name.
func (m *Manager) Session(address string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(address)
	if err != nil {
		return session.Info{}, err
	}
	return m.info(s), nil
}

func errNoSession(address string) error {
	return fmt.Errorf("Session %q does not exist. Use the full project/terminal name from the list tool.", address)
}

func (m *Manager) byID(id string) (*record, error) {
	if s := m.find(func(s *record) bool { return s.id == id }); s != nil {
		return s, nil
	}
	return nil, errors.New("The terminal is already closed.")
}

// running is like byID, but rejects terminals that have not been reopened yet.
func (m *Manager) running(id string) (*record, error) {
	s, err := m.byID(id)
	if err == nil && s.pty == nil {
		return nil, errors.New("The terminal is not open yet.")
	}
	return s, err
}

// HasAgent reports whether one of the processes is a running AI CLI session. Shells do not count,
// because an AI CLI that the user runs there is not a child session.
func (m *Manager) HasAgent(pids []int) bool { _, ok := m.AgentOf(pids); return ok }

// AgentOf returns the session that HasAgent finds.
func (m *Manager) AgentOf(pids []int) (session.Info, bool) {
	s := m.find(func(s *record) bool {
		return s.spec.Kind.IsAgent() && s.pty != nil && !s.dead && slices.Contains(pids, s.pty.Pid())
	})
	if s == nil {
		return session.Info{}, false
	}
	return m.info(s), true
}

// List returns AI CLI sessions only, for MCP.
func (m *Manager) List() []session.Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []session.Info{}
	for _, s := range m.sessions {
		if s.spec.Kind.IsAgent() {
			out = append(out, m.infoLocked(s))
		}
	}
	return out
}

// Busy reports whether any process is still running.
func (m *Manager) Busy() bool {
	return m.find(func(s *record) bool { return s.pty != nil && !s.dead }) != nil
}

// withPreset fills in the model and permission mode that o leaves empty from the settings.
func (m *Manager) withPreset(o session.StartOptions) session.StartOptions {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.cfg.Presets[cmp.Or(o.Kind, session.Claude)]
	o.Model = cmp.Or(o.Model, p.Model)
	o.PermissionMode = cmp.Or(o.PermissionMode, p.PermissionMode)
	return o
}

// StartAgent is Start for MCP.
func (m *Manager) StartAgent(o session.StartOptions) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	if err := session.CheckAgentStart(o); err != nil {
		return session.Info{}, err
	}
	// Applied after the check: the settings may choose auto or default, an agent may not.
	return m.Start(m.withPreset(o))
}

// Start opens a new terminal and returns right away without waiting for it to be ready.
func (m *Manager) Start(o session.StartOptions) (session.Info, error) { return m.start(o, nil) }

func (m *Manager) start(o session.StartOptions, from *session.Origin) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	var browser *preparedBrowser
	if from == nil {
		browser = m.browserForStart(o)
	}
	defer browser.discard()
	m.mu.Lock()
	s, err := m.createLocked(o, from, browser)
	if err != nil {
		m.mu.Unlock()
		return session.Info{}, err
	}
	info := m.infoLocked(s)
	m.mu.Unlock()

	m.run(s)
	m.changed()
	return info, nil
}

func (m *Manager) createLocked(o session.StartOptions, from *session.Origin, browser *preparedBrowser) (*record, error) {
	o.Kind = cmp.Or(o.Kind, session.Claude)
	var p *project
	if o.ProjectID != "" {
		i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == o.ProjectID })
		if i < 0 {
			return nil, errNoProject
		}
		p = m.projects[i]
		o.Cwd = cmp.Or(o.Cwd, p.path)
		if from != nil && o.Cwd != p.path {
			return nil, session.ErrMoved // since the caller has checked the folder
		}
	} else {
		var err error
		if p, err = m.projectForLocked(o.Cwd); err != nil {
			return nil, err
		}
	}
	isNew := p == nil
	if isNew {
		p = &project{id: rand.Text(), name: m.projectNameLocked(o.Cwd), path: filepath.Clean(o.Cwd)}
	}

	if o.Name == "" {
		o.Name = session.FreeName(string(o.Kind), func(name string) bool { return m.terminalLocked(p, name) != nil })
	} else if m.terminalLocked(p, o.Name) != nil {
		return nil, errTerminalExists(o.Name, p)
	}

	t := spec{Kind: o.Kind, Name: o.Name, Cwd: o.Cwd, Origin: from}
	if o.Kind.IsAgent() {
		t.Model, t.PermissionMode = o.Model, cmp.Or(o.PermissionMode, o.Kind.StrictestMode())
	}
	s, err := m.launchLocked(p, t, browser)
	if err != nil {
		return nil, err
	}
	if isNew {
		m.projects = append(m.projects, p)
	}
	m.sessions = append(m.sessions, s)
	return s, nil
}

func (m *Manager) terminalLocked(p *project, name string) *record {
	if i := slices.IndexFunc(m.sessions, func(s *record) bool { return s.project == p && s.spec.Name == name }); i >= 0 {
		return m.sessions[i]
	}
	return nil
}

func errTerminalExists(name string, p *project) error {
	return fmt.Errorf("Terminal %q already exists in project %q.", name, p.name)
}

// Rename changes the name of a session within its project, on behalf of MCP. It keeps running and
// keeps its place on screen.
func (m *Manager) Rename(address, name string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(address)
	if err != nil {
		return session.Info{}, err
	}
	return m.rename(s, name)
}

// RenameTerminal is Rename for the user in the app window, who can also rename a shell.
func (m *Manager) RenameTerminal(id, name string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byID(id)
	if err != nil {
		return session.Info{}, err
	}
	return m.rename(s, name)
}

func (m *Manager) rename(s *record, name string) (session.Info, error) {
	if err := session.CheckName(name); err != nil {
		return session.Info{}, err
	}
	m.mu.Lock()
	if !slices.Contains(m.sessions, s) {
		m.mu.Unlock()
		return session.Info{}, errors.New("The terminal has already been opened or closed.")
	}
	if other := m.terminalLocked(s.project, name); other != nil && other != s {
		m.mu.Unlock()
		return session.Info{}, errTerminalExists(name, s.project)
	}
	if from := s.spec.Name; from != name {
		s.project.layout = session.RenameTile(s.project.layout, from, name)
		s.spec.Name = name
	}
	info := m.infoLocked(s)
	m.mu.Unlock()
	m.changed()
	return info, nil
}

// Open restarts a saved or ended terminal. An AI CLI continues its last conversation;
// a shell starts fresh in the same folder.
func (m *Manager) Open(id string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	old, err := m.byID(id)
	if err != nil {
		return session.Info{}, err
	}
	if old.pty != nil {
		if m.info(old).Status != session.Ended {
			return session.Info{}, errors.New("The terminal is still running.")
		}
		select {
		case <-old.exit:
		case <-time.After(killTimeout):
			return session.Info{}, errors.New("The previous process has not stopped yet. Try again in a moment.")
		}
	}

	browser := m.askBrowser(m.info(old))
	defer browser.discard()
	m.mu.Lock()
	i := slices.Index(m.sessions, old)
	if i < 0 {
		m.mu.Unlock()
		return session.Info{}, errors.New("The terminal has already been opened or closed.")
	}
	s, err := m.launchLocked(old.project, old.specLocked(), browser)
	if err != nil {
		m.mu.Unlock()
		return session.Info{}, err
	}
	m.sessions[i] = s
	info := m.infoLocked(s)
	m.mu.Unlock()

	old.release()
	m.run(s)
	m.changed()
	return info, nil
}

// Resume is Open for MCP.
func (m *Manager) Resume(name string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	return m.Open(s.id)
}

func (m *Manager) check(t spec) error {
	if err := session.CheckName(t.Name); err != nil {
		return err
	}
	if err := m.cfg.Folders.Check(t.Cwd); err != nil {
		return err
	}
	if t.Kind == session.Shell {
		return nil
	}
	return session.CheckAgent(t.Kind, t.Model, t.PermissionMode)
}

// launchLocked starts the terminal's program. The caller registers the session before releasing
// Manager.mu, so that the first hook cannot arrive before that. The program takes the browser that was
// prepared for it, if that still fits.
func (m *Manager) launchLocked(p *project, t spec, browser *preparedBrowser) (*record, error) {
	if m.closed {
		return nil, errors.New("The app is shutting down.")
	}
	if slices.ContainsFunc(m.held, func(dir string) bool { return m.folderHas(dir, t.Cwd) }) {
		return nil, errHeld
	}
	if w, _ := m.worktreeAt(t.Cwd); w.ID != "" && m.cfg.Folders.Check(t.Cwd) != nil {
		return nil, fmt.Errorf("The folder of the worktree is gone: %s. Open Worktrees in the menu of the project to make it again.", t.Cwd)
	}
	if err := m.check(t); err != nil {
		return nil, err
	}
	s := &record{
		id: rand.Text(), project: p, spec: t, state: session.NewState(t.Kind, t.Conversation),
		term: newTerminal(m.cfg.NewEmulator, defaultCols, defaultRows), input: newQueue(),
		exit: make(chan struct{}), changed: make(chan struct{}),
	}
	var server *session.MCPServer
	if browser.fits(p, t) {
		s.id, server, s.browserError = browser.info.ID, browser.server, browser.problem
	}
	s.term.configure(m.cfg.Options)
	s.term.onControl = m.cfg.OnChange
	switch {
	case t.Kind == session.Claude:
		s.term.onTitle = func(title string) { m.claudeTitle(s, title) }
	case t.Kind.IsAgent():
		s.term.onTitle = func(title string) { m.title(s, t.Kind.TitleStatus(title)) }
	}
	var err error
	s.pty, err = m.cfg.Programs.Start(m.cfg.Options, session.Launch{
		ID: s.id, Name: session.ChosenName(t.Kind, t.Name), Kind: t.Kind, Cwd: t.Cwd, Model: t.Model, PermissionMode: t.PermissionMode, Conversation: t.Conversation, Browser: server,
	}, defaultCols, defaultRows)
	if err != nil {
		return nil, err
	}
	if server != nil {
		// The session closes it from now on.
		s.browser, browser.server = server, nil
	}
	return s, nil
}

func (m *Manager) run(s *record) {
	drained := make(chan struct{})

	go s.input.drain(s.pty)
	go func() { // the emulator's replies to terminal queries
		buf := make([]byte, 4096)
		for {
			n, err := s.term.emu.Read(buf)
			s.input.push(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer close(drained)
		buf := make([]byte, 32*1024)
		for {
			n, err := s.pty.Read(buf)
			if n > 0 {
				s.term.write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		failed := s.pty.Wait() != nil
		// An error after FoxTerm has told the program to stop is not a failure of its turn.
		hungUp := s.hungUp.Load()
		// A grandchild process can keep the PTY open, so the remaining output is not awaited forever.
		select {
		case <-drained:
		case <-time.After(500 * time.Millisecond):
		}
		s.input.close()
		if s.browser != nil && s.browser.Close != nil {
			s.browser.Close()
		}
		// The conversation may have been deleted. The next open then starts fresh.
		lost := failed && s.spec.Conversation != "" && strings.Contains(s.term.text(0), s.spec.Kind.Lost())
		m.update(s, func() {
			s.dead = true
			s.discardLocked()
			s.releaseLocked()
			if failed && !hungUp && s.spec.Kind.IsAgent() {
				s.state.ProgramFailed()
			}
			if lost {
				s.state.ForgetConversation()
			}
		})
		s.term.end()
		close(s.exit)
	}()
}

// hangUp tells the terminal's process to stop.
func (s *record) hangUp() {
	if s.pty == nil {
		return
	}
	select {
	case <-s.exit:
	default:
		if !s.hungUp.Swap(true) {
			s.pty.Hangup()
		}
	}
}

// terminate stops the terminal's process and waits for it to exit.
func (s *record) terminate() {
	if s.pty == nil {
		return
	}
	select {
	case <-s.exit:
		return
	default:
	}
	s.hangUp()
	select {
	case <-s.exit:
	case <-time.After(killTimeout):
		s.pty.Kill()
		<-s.exit
	}
}

func (s *record) release() {
	if s.pty != nil {
		_ = s.pty.Close()
		_ = s.term.emu.Close()
	}
}

// remove stops a terminal, then removes it from its project.
func (m *Manager) remove(s *record) session.Info {
	last := m.info(s)
	s.terminate()
	m.mu.Lock()
	n := len(m.sessions)
	m.sessions = slices.DeleteFunc(m.sessions, func(x *record) bool { return x == s })
	removed := len(m.sessions) < n
	m.mu.Unlock()
	if removed {
		s.release()
		m.changed()
	}
	return last
}

// Stop closes a session on behalf of MCP. Its conversation can still be continued outside the app.
func (m *Manager) Stop(name string) (session.Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	return m.remove(s), nil
}

// Remove closes a terminal from the UI.
func (m *Manager) Remove(id string) error {
	s, err := m.byID(id)
	if err == nil {
		m.remove(s)
	}
	return err
}

// Shutdown stops all processes. The terminals stay saved so they can be reopened.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	all := slices.Clone(m.sessions)
	m.mu.Unlock()
	// Releasing ends the goroutine that reads each emulator, so that a manager can be collected.
	each(all, func(s *record) {
		s.terminate()
		s.release()
	})
}

// claudeTitle ends the wait for the user as soon as the title shows that all dialogs were answered.
func (m *Manager) claudeTitle(s *record, title string) {
	m.mu.Lock()
	before := s.state.Status()
	left, asked := s.state.ReadTitle(title), s.state.Asked()
	reopened := s.state.Status() != before
	m.mu.Unlock()
	if reopened {
		m.update(s, s.reactedLocked)
	}
	if left {
		time.AfterFunc(session.AnswerDelay, func() {
			m.update(s, func() {
				if s.state.Asked() == asked {
					s.state.SetAnswered(true)
				}
			})
		})
	}
}

// title records the status shown in the terminal title.
func (m *Manager) title(s *record, next session.Status) {
	m.mu.Lock()
	same := next == "" || next == s.shown
	if !same {
		s.shown = next
		if next == session.Idle {
			s.state.WasReady() // also if this only lasts for a moment
		}
	}
	settle := next == session.Idle && s.state.Phase() == session.Starting
	m.mu.Unlock()
	switch {
	case same:
	case settle:
		time.AfterFunc(settleDelay, func() {
			m.update(s, func() {
				if s.shown == session.Idle && s.state.Phase() == session.Starting {
					s.state.Show(session.Idle)
				}
			})
		})
	default:
		m.update(s, func() {
			if next == session.Working {
				s.takenLocked()
			}
			s.state.Show(next)
			s.reactedLocked()
		})
	}
}

// Hook records an event from a hook of the AI CLI.
func (m *Manager) Hook(id string, e session.Event) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	// Some hooks come with every piece of text that the CLI shows, and must not update the pages each time.
	if s.spec.Kind.IsAgent() && session.ChangesStatus(e.Name) {
		m.update(s, func() {
			if e.Name == "UserPromptSubmit" {
				s.takenLocked()
			}
			s.state.Apply(s.spec.Kind, e)
			s.reactedLocked()
		})
	}
	return nil
}

// reactedLocked ends a submission once the program reacts to it, or moves on without it.
func (s *record) reactedLocked() {
	idle := s.state.Status() == session.Idle
	if s.delivering && idle {
		return // Enter was not pressed yet, or a moment ago
	}
	if s.question != nil && !idle {
		s.discardLocked()
	}
	if s.submission == submitted || !idle {
		s.submission = noSubmission
	}
}

// Type types text without Enter on behalf of MCP.
func (m *Manager) Type(name, text string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	s.sending.Lock()
	defer s.sending.Unlock()
	if err := session.CheckInput(s.spec.Kind, m.info(s).Status, text); err != nil {
		return session.Info{}, err
	}
	text = strings.TrimSpace(text)
	if text == "/" && m.skipConfirm(s) {
		return session.Info{}, errors.New("The user turned off confirming, so the list of commands is not available. Type the whole command instead.")
	}
	if s.term.mode(2004) {
		text = "\x1b[200~" + text + "\x1b[201~"
	} else if strings.Contains(text, "\n") {
		return session.Info{}, errors.New("The session does not accept text with several lines right now, because each line could be submitted.")
	}
	m.mu.Lock()
	if err = s.agentMayLocked(); err == nil {
		s.noteLocked(text)
		s.input.push([]byte(text))
	}
	m.mu.Unlock()
	if err != nil {
		return session.Info{}, err
	}
	time.Sleep(pasteDelay)
	return m.info(s), nil
}

func (m *Manager) skipConfirm(s *record) bool {
	m.mu.Lock()
	skip, project := m.cfg.SkipConfirm, s.project.id
	m.mu.Unlock()
	return skip && !m.MustConfirm(project)
}

// MustConfirm is the one of Config.
func (m *Manager) MustConfirm(projectID string) bool {
	return m.cfg.MustConfirm != nil && m.cfg.MustConfirm(projectID)
}

// Submit asks the user to confirm on behalf of MCP, and Confirm then presses Enter. If the user takes
// too long, the question stays open. With SkipConfirm it presses Enter right away.
func (m *Manager) Submit(ctx context.Context, name string) (session.Info, error) {
	return m.submit(ctx, name, false)
}

// Prompt is Type and then Submit, for an agent that does not look at the screen in between. If the input
// of the CLI may hold other text, which would be submitted as well, it asks the user even with SkipConfirm.
func (m *Manager) Prompt(ctx context.Context, name, text string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	if strings.TrimSpace(text) == "/" {
		return session.Info{}, errors.New("A slash alone only opens the list of commands. Type the whole command, or use input_prompt.")
	}
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	m.mu.Lock()
	other := s.leftover // Type sets it too
	m.mu.Unlock()
	if _, err := m.Type(name, text); err != nil {
		return session.Info{}, err
	}
	i, err := m.submit(ctx, name, other)
	if err != nil {
		return session.Info{}, fmt.Errorf("The text was typed, but not submitted: %w", err)
	}
	return i, nil
}

// submit is Submit. With ask, it asks the user even with SkipConfirm.
func (m *Manager) submit(ctx context.Context, name string, ask bool) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	// Not held while waiting, so that other input is rejected instead of blocked.
	s.sending.Lock()
	if err := session.CheckSubmit(m.info(s).Status); err != nil {
		s.sending.Unlock()
		return session.Info{}, err
	}
	if !ask && m.skipConfirm(s) {
		defer s.sending.Unlock()
		m.update(s, func() {
			if err = s.agentMayLocked(); err == nil {
				m.submittedLocked(s)
				s.input.push([]byte("\r"))
			}
		})
		if err != nil {
			return session.Info{}, err
		}
		return m.info(s), nil
	}
	m.update(s, func() { s.submission, s.confirmID = asking, rand.Text() })
	s.sending.Unlock()
	return m.until(ctx, s, confirmTimeout, reached(session.ForAnswer)), nil
}

// errQuestionChanged is for an answer that is late: what Enter does now is not what the user saw.
var errQuestionChanged = errors.New("The question has changed. Check the terminal and answer again.")

// Confirm is Answer from a window that does not show the text of an agent on another computer.
func (m *Manager) Confirm(id, confirmID string, ok bool) error {
	return m.Answer(id, confirmID, session.Answer{OK: ok})
}

// Answer answers Submit and Delegated.Ask. It is only available from the UI. confirmID is the one of
// the question that the user saw. It answers as the owner in the app window, see AnswerFrom.
func (m *Manager) Answer(id, confirmID string, a session.Answer) error {
	return m.AnswerFrom(id, session.Seat{}, confirmID, a)
}

// AnswerFrom is Answer of someone somewhere. An answer that presses Enter is typing, so it is refused while
// another person has control.
func (m *Manager) AnswerFrom(id string, by session.Seat, confirmID string, a session.Answer) error {
	if err := m.Locked(); err != nil {
		return err
	}
	s, err := m.running(id)
	if err != nil {
		return err
	}
	bracketed := s.term.mode(2004)
	m.mu.Lock()
	var events []session.ControlEvent
	asked := m.infoLocked(s)
	switch open := asked.ConfirmID; {
	case open == "":
		err = errors.New("There is nothing to confirm anymore.")
	case open != confirmID:
		err = errQuestionChanged
	case a.OK && !s.mayLocked(by):
		err = s.refusedLocked(by)
	case a.OK && s.isAgentShell():
		if err = m.runCommandLocked(s, a); err == nil {
			events = m.claimLocked(s, by)
		}
	case a.OK && s.question != nil:
		if err = m.deliverLocked(s, a, bracketed); err == nil {
			events = m.claimLocked(s, by)
		}
	case a.OK:
		events = m.claimLocked(s, by)
		s.chain = 0
		m.submittedLocked(s)
		s.input.push([]byte("\r"))
	default:
		s.submission = declined
		if s.question != nil {
			s.endDraftLocked()
			s.question = nil
			s.declineMessageLocked()
		}
		s.changedLocked()
	}
	m.mu.Unlock()
	m.tell(events)
	if err != nil {
		return err
	}
	if asked.Question != nil && asked.Origin != nil && m.cfg.OnAnswer != nil {
		m.cfg.OnAnswer(asked, a.OK)
	}
	m.changed()
	return nil
}

// submittedLocked shows the session as working from just before Enter until the program reacts.
func (m *Manager) submittedLocked(s *record) {
	s.submission = submitted
	s.state.Sent(true) // also if the user has confirmed it
	s.enterLocked("\r")
	s.changedLocked()
	events := s.state.Events()
	time.AfterFunc(sendTimeout, func() {
		m.update(s, func() {
			if s.submission == submitted && s.state.Events() == events {
				s.submission = noSubmission
			}
		})
	})
}

// Key presses keys in order on behalf of MCP.
func (m *Manager) Key(name string, names []string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	s.sending.Lock()
	defer s.sending.Unlock()
	for _, n := range names {
		k, ok := session.FindKey(n)
		if !ok {
			return session.Info{}, fmt.Errorf("Unknown key: %s", n)
		}
		if err := session.CheckKey(s.spec.Kind, m.info(s).Status, n); err != nil {
			return session.Info{}, err
		}
		seq := k.Sequence(s.term.mode(1))
		m.mu.Lock()
		if err = s.agentMayLocked(); err == nil {
			s.noteLocked(seq)
			s.input.push([]byte(seq))
		}
		m.mu.Unlock()
		if err != nil {
			return session.Info{}, err
		}
		time.Sleep(keyDelay)
	}
	return m.info(s), nil
}

// Wait blocks until the session finishes working, asks a question, or needs permission. It also waits
// for the user to answer Submit.
func (m *Manager) Wait(ctx context.Context, name string, timeout time.Duration) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	return m.until(ctx, s, timeout, reached(session.ForDone)), nil
}

// WaitReady waits until the session is ready to accept a prompt after Start.
func (m *Manager) WaitReady(ctx context.Context, name string) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.byName(name)
	if err != nil {
		return session.Info{}, err
	}
	return m.until(ctx, s, m.cfg.StartTimeout, reached(session.ForReady)), nil
}

// until returns the latest state once the condition is met, the session ends, or time runs out.
func (m *Manager) until(ctx context.Context, s *record, timeout time.Duration, done func(session.Info) bool) session.Info {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		m.mu.Lock()
		info, changed := m.infoLocked(s), s.changed
		m.mu.Unlock()
		if done(info) || info.Status == session.Ended {
			return info
		}
		select {
		case <-changed:
		case <-deadline.C:
			return info
		case <-ctx.Done():
			return info
		}
	}
}

// Screen reads the screen as plain text.
func (m *Manager) Screen(name string, history int) (string, error) {
	if err := m.Locked(); err != nil {
		return "", err
	}
	s, err := m.byName(name)
	if err != nil {
		return "", err
	}
	return s.text(history), nil
}

func (s *record) text(history int) string {
	if s.term == nil {
		return ""
	}
	return s.term.text(history)
}

// Input is InputFrom of the owner in the app window of this computer, without a viewer that would decide on
// the size.
func (m *Manager) Input(id, data, confirmID string) error {
	return m.InputFrom(id, session.Seat{}, "", data, confirmID)
}

// InputFrom forwards what someone types in the UI, at a viewer. It is not subject to the MCP guards,
// because this is where the user answers permission dialogs.
//
// While another person has control of the terminal, nothing is written, also not later. Otherwise whoever
// types has control. That does not give their viewer the size, which only TakeControl does, but typing in the
// app window takes it back. What a terminal reports by itself does neither.
//
// Pressing Enter in the terminal answers the question of Submit too. confirmID is the one of the
// question that the user saw while typing, or "". If that is not the current one, Enter would do
// something else than the user meant, so nothing is typed. The question of Delegated.Ask is not
// answered this way, because its text is not in the terminal.
func (m *Manager) InputFrom(id string, by session.Seat, viewer, data, confirmID string) error {
	if err := m.Locked(); err != nil {
		return err
	}
	s, err := m.running(id)
	if err != nil {
		return err
	}
	// Nothing that a terminal reports has a line break, so one from another person is always typing.
	keys := session.Typed(data) || !by.Person.Owner() && strings.ContainsAny(data, "\r\n")
	var events []session.ControlEvent
	changed, resized := false, false
	// Before the locks, so that it runs without them.
	defer func() {
		if changed {
			m.changed()
		}
		if resized {
			m.cfg.OnChange()
		}
		m.tell(events)
	}()
	home := false
	if keys && viewer != "" {
		// A resize that has started must not end after control has changed.
		s.resizing.Lock()
		defer s.resizing.Unlock()
		switch controller, _, err := s.term.control(viewer); {
		case err == nil:
			home = controller == "" || s.term.controlledByOther(by)
		case by.Connection != "":
			return err
		}
		// The app window may not show the terminal anymore. What was typed there still counts.
	}
	bracketed := s.term.mode(2004)
	// One lock for who may type and for writing it, so that nothing slips through while control moves.
	m.mu.Lock()
	defer m.mu.Unlock()
	if !s.mayLocked(by) {
		if !keys {
			return nil // a report of the terminal, which is dropped without a word
		}
		return s.refusedLocked(by)
	}
	if keys {
		events = m.claimLocked(s, by)
	}
	if s.delivering {
		s.held = append(s.held, data...)
		resized = home && s.term.setController("")
		return nil
	}
	typed, open := s.typed, ""
	seen := s.typed.AsEnter(s.spec.Kind, s.state.InDialog(), data)
	pressed := typed.Enter(seen, bracketed)
	if pressed && s.question == nil {
		if open = m.infoLocked(s).ConfirmID; open != confirmID {
			return errQuestionChanged
		}
	}
	changed = s.noteLocked(seen)
	if open != "" {
		m.submittedLocked(s)
		changed = true
	}
	if pressed {
		// The Enter that answers the question of Submit sends the agent's text, and one in a dialog sends no
		// prompt.
		if open == "" && !s.state.InDialog() {
			s.sentByUserLocked()
		}
		s.enterLocked(seen)
	}
	s.typed = typed
	s.input.push([]byte(data))
	resized = home && s.term.setController("")
	return nil
}
