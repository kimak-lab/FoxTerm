// Package session manages projects and their terminals: interactive AI CLI sessions or shells inside a PTY.
package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"foxterm/internal/pty"
)

// NamePattern is the valid form of project and terminal names.
const NamePattern = `^[a-z0-9][a-z0-9-]{0,31}$`

// AddressPattern is the form of a terminal's full name: project/terminal.
const AddressPattern = `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9-]{0,31}$`

// ModelPattern is the valid form of a model alias or ID.
const ModelPattern = `^[A-Za-z0-9][\w.:/\[\]-]*$`

var (
	nameRE  = regexp.MustCompile(NamePattern)
	modelRE = regexp.MustCompile(ModelPattern)

	// PermissionModes are the permission modes that can be chosen when opening a session, from the UI or MCP.
	PermissionModes = []string{"manual", "plan", "acceptEdits"}
)

// AutoMode leaves permission decisions to the CLI's own classifier. Only the user may choose it, in
// the UI: for a new terminal, or in the settings, which MCP sessions follow. Over MCP, the Shift+Tab
// key can still switch a running session to it.
const AutoMode = "auto"

// DefaultMode passes no permission flag, so the CLI's own configuration decides, which may allow
// more than AutoMode. Like AutoMode, only the user may choose it.
const DefaultMode = "default"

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

// Kind is the type of program in a terminal.
type Kind string

const (
	Claude Kind = "claude"
	Codex  Kind = "codex"
	// Shell is only available from the UI. Over MCP, a shell would bypass the permission guards.
	Shell Kind = "shell"
)

// Preset is the model and permission mode that the settings give an AI CLI. An empty model means
// the CLI's own default.
type Preset struct {
	Model          string
	PermissionMode string
}

// Options are the settings that can change while the app is running.
type Options struct {
	// Presets are used by sessions opened over MCP, by type, where the agent names no model or
	// permission mode.
	Presets map[Kind]Preset
	// Claude is the path or name of the claude program.
	Claude string
	// Codex is the path or name of the codex program.
	Codex string
	// Shell is the path of the shell; it defaults to DefaultShell.
	Shell string
	// Scrollback is the number of lines kept above the screen; it defaults to 10,000.
	Scrollback int
	// Light means the UI shows terminals on a light background.
	Light bool
	// SkipConfirm lets Submit press Enter without asking the user.
	SkipConfirm bool
}

type Config struct {
	Options
	// Hook is the hook command. It is told the Socket and the session ID, as arguments or in
	// the environment.
	Hook   []string
	Socket string
	Env    []string
	// Store is the project list file. If empty, the list is not saved.
	Store string
	// StartTimeout limits the wait in WaitReady; it defaults to 15 seconds.
	StartTimeout time.Duration
	// OnChange is called whenever the list or a session's status changes.
	OnChange func()
	// OnAnswer is called when the user has answered an agent on another computer.
	OnAnswer func(i Info, ok bool)
	// OnControl is called when who has control of a terminal has changed, or has been asked for it, without
	// the lock of the Manager. It can be nil.
	OnControl func(ControlEvent)
	// Browser gives the MCP server of the browser to an AI CLI session that is about to be opened, and
	// that the user allows to use one. It returns nothing for any other, and an error that says why one
	// that is allowed gets none; that one opens anyway. It is called without the lock of the Manager, so
	// it may call it, and it is never called for a session that an agent on another computer opened. It
	// can be nil.
	Browser func(Info) (*MCPServer, error)
	// Worktree returns the worktree of FoxTerm that has a folder, and whether the folder is where worktrees
	// are made. It is called with the lock of the Manager, so it must not call it. It can be nil.
	Worktree func(path string) (Worktree, bool)
	// OnMoved is called when a project has got another folder, without the lock of the Manager. It can be
	// nil.
	OnMoved func(projectID, from, to string)
	// OnRenamed and OnProjectRemoved, if set, are told before OnChange, for what is kept by the names of
	// terminals or by the ID of a project. name is the name that the project had.
	OnRenamed        func(projectID, from, to string)
	OnProjectRemoved func(projectID, name string)
}

// StartOptions selects the project by ProjectID, or by Cwd if ProjectID is empty.
type StartOptions struct {
	ProjectID string `json:"projectId"`
	// Kind defaults to Claude.
	Kind Kind `json:"kind"`
	// Name may be empty; it is then derived from the terminal type.
	Name string `json:"name"`
	// Cwd defaults to the project folder.
	Cwd            string `json:"cwd"`
	Model          string `json:"model"`
	PermissionMode string `json:"permissionMode"`
}

// Info is the state of a session at one point in time.
type Info struct {
	// ID changes every time the terminal is reopened.
	ID          string   `json:"id"`
	ProjectID   string   `json:"projectId"`
	Project     string   `json:"project"`
	Kind        Kind     `json:"kind"`
	Name        string   `json:"name"`
	Cwd         string   `json:"cwd"`
	Status      Status   `json:"status"`
	SessionID   string   `json:"sessionId"`
	LastMessage string   `json:"lastMessage"`
	Error       string   `json:"error"`
	Waiting     []string `json:"waiting"`
	// Resumable means there is a conversation that can be continued.
	Resumable bool `json:"resumable"`
	// Declined means the user refused the last request to send.
	Declined bool `json:"declined"`
	// ConfirmID is a new ID for every question of Submit, while Status is Confirm.
	ConfirmID string `json:"confirmId"`
	// Controller is the ID of the viewer that decides on the size, or "" for the app window.
	Controller string `json:"controller"`
	// Origin is the computer whose agent opened the session, or nil if it was not opened from another one.
	Origin *Origin `json:"origin,omitempty"`
	// Question is what Confirm is about, if an agent on another computer asks.
	Question *SendQuestion `json:"question,omitempty"`
	// Unsent is why the last text of an agent on another computer was not sent, or "".
	Unsent Unsent `json:"unsent,omitempty"`
	// BrowserError is why a session that the user allows to use a browser was opened without one, or "".
	BrowserError string `json:"browserError,omitempty"`
	// Worktree is the worktree of FoxTerm that the folder of the terminal is in, or nil.
	Worktree *Worktree `json:"worktree,omitempty"`
	// Turn is the last turn of an AI CLI that has ended, or nil before the first one. It is never set by a
	// computer with an earlier version.
	Turn *Turn `json:"turn,omitempty"`

	events int
}

// Address is the terminal's full name in MCP.
func (i Info) Address() string { return i.Project + "/" + i.Name }

// submission is the progress of a request over MCP to press Enter.
type submission int

const (
	noSubmission submission = iota
	asking
	// submitted lasts until the program reacts. Local slash commands never do, so it is limited.
	submitted
	declined
)

type session struct {
	id      string
	project *project
	spec    spec

	// All empty for a terminal that has not been reopened yet.
	pty   *pty.PTY
	term  *terminal
	input *queue
	exit  chan struct{}
	// hungUp means that FoxTerm has told the program to stop. It is only told once: a program can save its
	// state when it gets a hangup.
	hungUp atomic.Bool
	// browser is the server that the program was given, nil for none, and browserError why it got none
	// although it is allowed. Both are set when the program starts.
	browser      *MCPServer
	browserError string
	// sending serializes MCP input, so that two texts do not get mixed up.
	sending sync.Mutex
	// resizing keeps the sizes of the emulator and the program the same.
	resizing sync.Mutex

	// Guarded by Manager.mu.
	state state
	dead  bool
	// shown is the last status read from the terminal title.
	shown      Status
	submission submission
	confirmID  string
	typed      typing
	changed    chan struct{}

	// draft is the text of an agent on another computer that was not sent yet. It is not in the
	// terminal. question is set while the user is asked about it.
	draft    string
	question *SendQuestion
	unsent   Unsent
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
}

type Manager struct {
	cfg      Config
	mu       sync.Mutex
	projects []*project
	sessions []*session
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
func (m *Manager) Configure(o Options) {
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

func (s *session) specLocked() spec {
	t := s.spec
	t.Conversation = s.state.conversation
	return t
}

func (m *Manager) infoLocked(s *session) Info {
	i := Info{
		ID: s.id, ProjectID: s.project.id, Project: s.project.name, Kind: s.spec.Kind, Name: s.spec.Name, Cwd: s.spec.Cwd,
		Status: s.state.status(), SessionID: s.state.sessionID, Resumable: s.state.conversation != "",
		LastMessage: s.state.lastMessage, Error: s.state.err, Waiting: s.state.waiting(), events: s.state.events,
		Origin: s.spec.Origin, Unsent: s.unsent, BrowserError: s.browserError,
	}
	if s.term != nil {
		i.Controller = s.term.controlledBy()
	}
	if s.state.turn.Number > 0 {
		turn := s.state.turn
		i.Turn = &turn
	}
	if w, _ := m.worktreeAt(s.spec.Cwd); w.ID != "" {
		i.Worktree = &w
	}
	if i.Status == Idle {
		switch s.submission {
		case asking:
			i.Status, i.ConfirmID = Confirm, s.confirmID
			if s.question != nil {
				i.Question = &SendQuestion{From: s.question.From, Text: s.question.Text, Leftover: s.leftover}
			}
		case submitted:
			i.Status = Working
		case declined:
			i.Declined = true
		}
	}
	if s.dead {
		i.Status, i.ConfirmID, i.Question, i.Waiting = Ended, "", nil, []string{}
	}
	return i
}

func (m *Manager) info(s *session) Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infoLocked(s)
}

// changedLocked notifies everyone waiting on the session.
func (s *session) changedLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// update changes one session, then notifies everyone waiting on it.
func (m *Manager) update(s *session, fn func()) {
	m.mu.Lock()
	fn()
	s.changedLocked()
	m.mu.Unlock()
	m.changed()
}

func (m *Manager) find(match func(*session) bool) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.sessions, match); i >= 0 {
		return m.sessions[i]
	}
	return nil
}

// byName finds an AI CLI session for MCP. Shells are deliberately not visible here.
func (m *Manager) byName(address string) (*session, error) {
	project, name, _ := strings.Cut(address, "/")
	if s := m.find(func(s *session) bool {
		return s.spec.Kind.IsAgent() && s.project.name == project && s.spec.Name == name
	}); s != nil {
		return s, nil
	}
	return nil, errNoSession(address)
}

func errNoSession(address string) error {
	return fmt.Errorf("Session %q does not exist. Use the full project/terminal name from the list tool.", address)
}

func (m *Manager) byID(id string) (*session, error) {
	if s := m.find(func(s *session) bool { return s.id == id }); s != nil {
		return s, nil
	}
	return nil, errors.New("The terminal is already closed.")
}

// running is like byID, but rejects terminals that have not been reopened yet.
func (m *Manager) running(id string) (*session, error) {
	s, err := m.byID(id)
	if err == nil && s.pty == nil {
		return nil, errors.New("The terminal is not open yet.")
	}
	return s, err
}

// HasAgent reports whether one of the processes is a running AI CLI session. Shells do not count,
// because an AI CLI that the user runs there is not a child session.
func (m *Manager) HasAgent(pids []int) bool {
	return m.find(func(s *session) bool {
		return s.spec.Kind.IsAgent() && s.pty != nil && !s.dead && slices.Contains(pids, s.pty.Pid())
	}) != nil
}

// List returns AI CLI sessions only, for MCP.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Info{}
	for _, s := range m.sessions {
		if s.spec.Kind.IsAgent() {
			out = append(out, m.infoLocked(s))
		}
	}
	return out
}

// Busy reports whether any process is still running.
func (m *Manager) Busy() bool {
	return m.find(func(s *session) bool { return s.pty != nil && !s.dead }) != nil
}

// withPreset fills in the model and permission mode that o leaves empty from the settings.
func (m *Manager) withPreset(o StartOptions) StartOptions {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.cfg.Presets[cmp.Or(o.Kind, Claude)]
	o.Model = cmp.Or(o.Model, p.Model)
	o.PermissionMode = cmp.Or(o.PermissionMode, p.PermissionMode)
	return o
}

// checkAgentStart decides what an agent may open. Without a kind, it is Claude Code: clients from
// before Codex was supported send none.
func checkAgentStart(o StartOptions) error {
	if !cmp.Or(o.Kind, Claude).IsAgent() {
		return errors.New("Only the user may open this type of terminal, in the app window.")
	}
	if o.PermissionMode == AutoMode || o.PermissionMode == DefaultMode {
		return fmt.Errorf("Only the user may choose the %s permission mode, in the app window.", o.PermissionMode)
	}
	return nil
}

// StartAgent is Start for MCP.
func (m *Manager) StartAgent(o StartOptions) (Info, error) {
	if err := checkAgentStart(o); err != nil {
		return Info{}, err
	}
	// Applied after the check: the settings may choose auto or default, an agent may not.
	return m.Start(m.withPreset(o))
}

// Start opens a new terminal and returns right away without waiting for it to be ready.
func (m *Manager) Start(o StartOptions) (Info, error) { return m.start(o, nil) }

func (m *Manager) start(o StartOptions, from *Origin) (Info, error) {
	var browser *preparedBrowser
	if from == nil {
		browser = m.browserForStart(o)
	}
	defer browser.discard()
	m.mu.Lock()
	s, err := m.createLocked(o, from, browser)
	if err != nil {
		m.mu.Unlock()
		return Info{}, err
	}
	info := m.infoLocked(s)
	m.mu.Unlock()

	m.run(s)
	m.changed()
	return info, nil
}

func (m *Manager) createLocked(o StartOptions, from *Origin, browser *preparedBrowser) (*session, error) {
	o.Kind = cmp.Or(o.Kind, Claude)
	var p *project
	if o.ProjectID != "" {
		i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == o.ProjectID })
		if i < 0 {
			return nil, errNoProject
		}
		p = m.projects[i]
		o.Cwd = cmp.Or(o.Cwd, p.path)
		if from != nil && o.Cwd != p.path {
			return nil, ErrMoved // since the caller has checked the folder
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
		o.Name = freeName(string(o.Kind), func(name string) bool { return m.terminalLocked(p, name) != nil })
	} else if m.terminalLocked(p, o.Name) != nil {
		return nil, errTerminalExists(o.Name, p)
	}

	t := spec{Kind: o.Kind, Name: o.Name, Cwd: o.Cwd, Origin: from}
	if a, ok := agents[o.Kind]; ok {
		t.Model, t.PermissionMode = o.Model, cmp.Or(o.PermissionMode, a.modes[0])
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

func (m *Manager) terminalLocked(p *project, name string) *session {
	if i := slices.IndexFunc(m.sessions, func(s *session) bool { return s.project == p && s.spec.Name == name }); i >= 0 {
		return m.sessions[i]
	}
	return nil
}

func errTerminalExists(name string, p *project) error {
	return fmt.Errorf("Terminal %q already exists in project %q.", name, p.name)
}

// Rename changes the name of a session within its project, on behalf of MCP. It keeps running and
// keeps its place on screen.
func (m *Manager) Rename(address, name string) (Info, error) {
	if !nameRE.MatchString(name) {
		return Info{}, errName
	}
	s, err := m.byName(address)
	if err != nil {
		return Info{}, err
	}
	m.mu.Lock()
	if !slices.Contains(m.sessions, s) {
		m.mu.Unlock()
		return Info{}, errors.New("The terminal has already been opened or closed.")
	}
	if other := m.terminalLocked(s.project, name); other != nil && other != s {
		m.mu.Unlock()
		return Info{}, errTerminalExists(name, s.project)
	}
	from := s.spec.Name
	if from != name {
		s.project.layout = renameTile(s.project.layout, from, name)
		s.spec.Name = name
	}
	info := m.infoLocked(s)
	m.mu.Unlock()
	if from != name && m.cfg.OnRenamed != nil {
		m.cfg.OnRenamed(info.ProjectID, from, name)
	}
	m.changed()
	return info, nil
}

// Open restarts a saved or ended terminal. An AI CLI continues its last conversation;
// a shell starts fresh in the same folder.
func (m *Manager) Open(id string) (Info, error) {
	old, err := m.byID(id)
	if err != nil {
		return Info{}, err
	}
	if old.pty != nil {
		if m.info(old).Status != Ended {
			return Info{}, errors.New("The terminal is still running.")
		}
		select {
		case <-old.exit:
		case <-time.After(killTimeout):
			return Info{}, errors.New("The previous process has not stopped yet. Try again in a moment.")
		}
	}

	browser := m.askBrowser(m.info(old))
	defer browser.discard()
	m.mu.Lock()
	i := slices.Index(m.sessions, old)
	if i < 0 {
		m.mu.Unlock()
		return Info{}, errors.New("The terminal has already been opened or closed.")
	}
	s, err := m.launchLocked(old.project, old.specLocked(), browser)
	if err != nil {
		m.mu.Unlock()
		return Info{}, err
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
func (m *Manager) Resume(name string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	return m.Open(s.id)
}

func (t spec) check() error {
	if !nameRE.MatchString(t.Name) {
		return errName
	}
	if err := checkFolder(t.Cwd); err != nil {
		return err
	}
	if t.Kind == Shell {
		return nil
	}
	return CheckAgent(t.Kind, t.Model, t.PermissionMode)
}

// CheckAgent reports whether an AI CLI can be started with this model and permission mode. An
// empty model means the CLI's own default.
func CheckAgent(kind Kind, model, permissionMode string) error {
	a, ok := agents[kind]
	if !ok {
		return fmt.Errorf("Unknown terminal type: %s", kind)
	}
	if model != "" && !modelRE.MatchString(model) {
		return fmt.Errorf("Invalid model: %s", model)
	}
	if permissionMode != AutoMode && permissionMode != DefaultMode && !slices.Contains(a.modes, permissionMode) {
		return fmt.Errorf("Invalid permission mode for %s: %s", a.label, permissionMode)
	}
	return nil
}

// launchLocked starts the terminal's program. The caller registers the session before releasing
// Manager.mu, so that the first hook cannot arrive before that. The program takes the browser that was
// prepared for it, if that still fits.
func (m *Manager) launchLocked(p *project, t spec, browser *preparedBrowser) (*session, error) {
	if m.closed {
		return nil, errors.New("The app is shutting down.")
	}
	if slices.ContainsFunc(m.held, func(dir string) bool { return folderHas(dir, t.Cwd) }) {
		return nil, errHeld
	}
	if w, _ := m.worktreeAt(t.Cwd); w.ID != "" && checkFolder(t.Cwd) != nil {
		return nil, fmt.Errorf("The folder of the worktree is gone: %s. Open Worktrees in the menu of the project to make it again.", t.Cwd)
	}
	if err := t.check(); err != nil {
		return nil, err
	}
	s := &session{
		id: rand.Text(), project: p, spec: t, state: newState(t),
		term: newTerminal(defaultCols, defaultRows), input: newQueue(),
		exit: make(chan struct{}), changed: make(chan struct{}),
	}
	var server *MCPServer
	if browser.fits(p, t) {
		s.id, server, s.browserError = browser.info.ID, browser.server, browser.problem
	}
	s.term.configure(m.cfg.Options)
	s.term.onControl = m.cfg.OnChange
	var cmd *exec.Cmd
	if t.Kind == Shell {
		cmd = exec.Command(cmp.Or(m.cfg.Shell, DefaultShell(m.cfg.Env)), shellArgs...)
		cmd.Env = ShellEnv(m.cfg.Env)
	} else {
		a := agents[t.Kind]
		path, args, env, err := a.command(m.cfg, s.id, t, server)
		if err != nil {
			return nil, err
		}
		if path, args, err = unwrap(path, args); err != nil {
			return nil, err
		}
		cmd = exec.Command(path, args...)
		cmd.Env = append(ChildEnv(m.cfg.Env), env...)
		if t.Kind == Claude {
			s.term.onTitle = func(title string) { m.claudeTitle(s, title) }
		} else if a.title != nil {
			s.term.onTitle = func(title string) { m.title(s, a.title(title)) }
		}
	}
	cmd.Dir = t.Cwd
	if runtime.GOOS != "windows" {
		cmd.Env = append(cmd.Env, "PWD="+t.Cwd)
	}

	var err error
	s.pty, err = pty.Start(cmd, defaultCols, defaultRows)
	if err != nil {
		return nil, fmt.Errorf("Cannot run %s: %w", cmd.Path, err)
	}
	if server != nil {
		// The session closes it from now on.
		s.browser, browser.server = server, nil
	}
	return s, nil
}

func (m *Manager) run(s *session) {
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
		lost := failed && s.spec.Conversation != "" && strings.Contains(s.term.text(0), agents[s.spec.Kind].lost)
		m.update(s, func() {
			s.dead = true
			s.discardLocked()
			s.releaseLocked()
			if failed && !hungUp && s.spec.Kind.IsAgent() {
				s.state.programFailed()
			}
			if lost {
				s.state.conversation = ""
			}
		})
		s.term.end()
		close(s.exit)
	}()
}

// hangUp tells the terminal's process to stop.
func (s *session) hangUp() {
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
func (s *session) terminate() {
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

func (s *session) release() {
	if s.pty != nil {
		_ = s.pty.Close()
		_ = s.term.emu.Close()
	}
}

// remove stops a terminal, then removes it from its project.
func (m *Manager) remove(s *session) Info {
	last := m.info(s)
	s.terminate()
	m.mu.Lock()
	n := len(m.sessions)
	m.sessions = slices.DeleteFunc(m.sessions, func(x *session) bool { return x == s })
	removed := len(m.sessions) < n
	m.mu.Unlock()
	if removed {
		s.release()
		m.changed()
	}
	return last
}

// Stop closes a session on behalf of MCP. Its conversation can still be continued outside the app.
func (m *Manager) Stop(name string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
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
	each(all, func(s *session) {
		s.terminate()
		s.release()
	})
}

// title records the status shown in the terminal title.
func (m *Manager) title(s *session, next Status) {
	m.mu.Lock()
	same := next == "" || next == s.shown
	if !same {
		s.shown = next
		s.state.ready = s.state.ready || next == Idle // also if this only lasts for a moment
	}
	settle := next == Idle && s.state.phase == Starting
	m.mu.Unlock()
	switch {
	case same:
	case settle:
		time.AfterFunc(settleDelay, func() {
			m.update(s, func() {
				if s.shown == Idle && s.state.phase == Starting {
					s.state.show(Idle)
				}
			})
		})
	default:
		m.update(s, func() {
			if next == Working {
				s.takenLocked()
			}
			s.state.show(next)
			s.reactedLocked()
		})
	}
}

// Hook records an event from a hook of the AI CLI.
func (m *Manager) Hook(id string, e Event) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	if a, ok := agents[s.spec.Kind]; ok {
		m.update(s, func() {
			if e.Name == "UserPromptSubmit" {
				s.takenLocked()
			}
			a.apply(&s.state, e)
			s.reactedLocked()
		})
	}
	return nil
}

// reactedLocked ends a submission once the program reacts to it, or moves on without it.
func (s *session) reactedLocked() {
	idle := s.state.status() == Idle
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
func (m *Manager) Type(name, text string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	s.sending.Lock()
	defer s.sending.Unlock()
	if err := checkInput(s.spec.Kind, m.info(s).Status, text); err != nil {
		return Info{}, err
	}
	text = strings.TrimSpace(text)
	if text == "/" && m.skipConfirm() {
		return Info{}, errors.New("The user turned off confirming, so the list of commands is not available. Type the whole command instead.")
	}
	if s.term.mode(2004) {
		text = "\x1b[200~" + text + "\x1b[201~"
	} else if strings.Contains(text, "\n") {
		return Info{}, errors.New("The session does not accept text with several lines right now, because each line could be submitted.")
	}
	m.mu.Lock()
	if err = s.agentMayLocked(); err == nil {
		s.noteLocked(text)
		s.input.push([]byte(text))
	}
	m.mu.Unlock()
	if err != nil {
		return Info{}, err
	}
	time.Sleep(pasteDelay)
	return m.info(s), nil
}

func (m *Manager) skipConfirm() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.SkipConfirm
}

// Submit asks the user to confirm on behalf of MCP, and Confirm then presses Enter. If the user takes
// too long, the question stays open. With SkipConfirm it presses Enter right away.
func (m *Manager) Submit(ctx context.Context, name string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	// Not held while waiting, so that other input is rejected instead of blocked.
	s.sending.Lock()
	if err := checkSubmit(m.info(s).Status); err != nil {
		s.sending.Unlock()
		return Info{}, err
	}
	if m.skipConfirm() {
		defer s.sending.Unlock()
		m.update(s, func() {
			if err = s.agentMayLocked(); err == nil {
				m.submittedLocked(s)
				s.input.push([]byte("\r"))
			}
		})
		if err != nil {
			return Info{}, err
		}
		return m.info(s), nil
	}
	m.update(s, func() { s.submission, s.confirmID = asking, rand.Text() })
	s.sending.Unlock()
	return m.until(ctx, s, confirmTimeout, ForAnswer.reachedBy), nil
}

// errQuestionChanged is for an answer that is late: what Enter does now is not what the user saw.
var errQuestionChanged = errors.New("The question has changed. Check the terminal and answer again.")

// Confirm is Answer from a window that does not show the text of an agent on another computer.
func (m *Manager) Confirm(id, confirmID string, ok bool) error {
	return m.Answer(id, confirmID, Answer{OK: ok})
}

// Answer answers Submit and Delegated.Ask. It is only available from the UI. confirmID is the one of
// the question that the user saw. It answers as the owner in the app window, see AnswerFrom.
func (m *Manager) Answer(id, confirmID string, a Answer) error {
	return m.AnswerFrom(id, Seat{}, confirmID, a)
}

// AnswerFrom is Answer of someone somewhere. An answer that presses Enter is typing, so it is refused while
// another person has control.
func (m *Manager) AnswerFrom(id string, by Seat, confirmID string, a Answer) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	bracketed := s.term.mode(2004)
	m.mu.Lock()
	var events []ControlEvent
	asked := m.infoLocked(s)
	switch open := asked.ConfirmID; {
	case open == "":
		err = errors.New("There is nothing to confirm anymore.")
	case open != confirmID:
		err = errQuestionChanged
	case a.OK && !s.mayLocked(by):
		err = s.refusedLocked(by)
	case a.OK && s.question != nil:
		if err = m.deliverLocked(s, a, bracketed); err == nil {
			events = m.claimLocked(s, by)
		}
	case a.OK:
		events = m.claimLocked(s, by)
		m.submittedLocked(s)
		s.input.push([]byte("\r"))
	default:
		s.submission = declined
		if s.question != nil {
			s.endDraftLocked()
			s.question = nil
		}
		s.changedLocked()
	}
	m.mu.Unlock()
	m.tell(events)
	if err != nil {
		return err
	}
	if asked.Question != nil && m.cfg.OnAnswer != nil {
		m.cfg.OnAnswer(asked, a.OK)
	}
	m.changed()
	return nil
}

// submittedLocked shows the session as working from just before Enter until the program reacts.
func (m *Manager) submittedLocked(s *session) {
	s.submission = submitted
	s.state.sentByAgent = true // also if the user has confirmed it
	s.enterLocked("\r")
	s.changedLocked()
	events := s.state.events
	time.AfterFunc(sendTimeout, func() {
		m.update(s, func() {
			if s.submission == submitted && s.state.events == events {
				s.submission = noSubmission
			}
		})
	})
}

// Key presses keys in order on behalf of MCP.
func (m *Manager) Key(name string, names []string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	s.sending.Lock()
	defer s.sending.Unlock()
	for _, n := range names {
		k, ok := findKey(n)
		if !ok {
			return Info{}, fmt.Errorf("Unknown key: %s", n)
		}
		if err := checkKey(s.spec.Kind, m.info(s).Status, n); err != nil {
			return Info{}, err
		}
		seq := k.normal
		if k.app != "" && s.term.mode(1) {
			seq = k.app
		}
		m.mu.Lock()
		if err = s.agentMayLocked(); err == nil {
			s.noteLocked(seq)
			s.input.push([]byte(seq))
		}
		m.mu.Unlock()
		if err != nil {
			return Info{}, err
		}
		time.Sleep(keyDelay)
	}
	return m.info(s), nil
}

// Wait blocks until the session finishes working, asks a question, or needs permission. It also waits
// for the user to answer Submit.
func (m *Manager) Wait(ctx context.Context, name string, timeout time.Duration) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	return m.until(ctx, s, timeout, ForDone.reachedBy), nil
}

// WaitReady waits until the session is ready to accept a prompt after Start.
func (m *Manager) WaitReady(ctx context.Context, name string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	return m.until(ctx, s, m.cfg.StartTimeout, ForReady.reachedBy), nil
}

// until returns the latest state once the condition is met, the session ends, or time runs out.
func (m *Manager) until(ctx context.Context, s *session, timeout time.Duration, done func(Info) bool) Info {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		m.mu.Lock()
		info, changed := m.infoLocked(s), s.changed
		m.mu.Unlock()
		if done(info) || info.Status == Ended {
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
	s, err := m.byName(name)
	if err != nil {
		return "", err
	}
	return s.text(history), nil
}

func (s *session) text(history int) string {
	if s.term == nil {
		return ""
	}
	return s.term.text(history)
}

// Input is InputFrom of the owner in the app window of this computer, without a viewer that would decide on
// the size.
func (m *Manager) Input(id, data, confirmID string) error {
	return m.InputFrom(id, Seat{}, "", data, confirmID)
}

// InputFrom forwards what someone types in the UI, at a viewer. It is not subject to the MCP guards,
// because this is where the user answers permission dialogs.
//
// While another person has control of the terminal, nothing is written, also not later. Otherwise whoever
// types has control, and their viewer decides on the size. What a terminal reports by itself gives
// neither.
//
// Pressing Enter in the terminal answers the question of Submit too. confirmID is the one of the
// question that the user saw while typing, or "". If that is not the current one, Enter would do
// something else than the user meant, so nothing is typed. The question of Delegated.Ask is not
// answered this way, because its text is not in the terminal.
func (m *Manager) InputFrom(id string, by Seat, viewer, data, confirmID string) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	// Nothing that a terminal reports has a line break, so one from another person is always typing.
	keys := Typed(data) || !by.Person.Owner() && strings.ContainsAny(data, "\r\n")
	var events []ControlEvent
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
	size, sizes := "", false
	if keys && viewer != "" {
		// A resize that has started must not end after control has changed.
		s.resizing.Lock()
		defer s.resizing.Unlock()
		switch controller, _, err := s.term.control(viewer); {
		case err == nil:
			size, sizes = controller, true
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
		resized = sizes && s.term.setController(size)
		return nil
	}
	typed, open := s.typed, ""
	seen := s.asEnterLocked(data)
	pressed := typed.enter(seen, bracketed)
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
		if open == "" && !s.inDialogLocked() {
			s.state.sentByAgent = false
		}
		s.enterLocked(seen)
	}
	s.typed = typed
	s.input.push([]byte(data))
	resized = sizes && s.term.setController(size)
	return nil
}
