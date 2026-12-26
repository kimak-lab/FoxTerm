package lsp

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/realpath"
)

// Config is what a Manager needs.
type Config struct {
	// Folder is where the list of what the user allows is kept.
	Folder string
	// Env is the environment of the app, which the servers get.
	Env []string
	// Projects returns the projects of this computer, as they are now. There is support for no others.
	Projects func() []session.Project
	// OnChange is told the ID of a project whose Status has changed. diagnostics means that a server
	// asks for the errors to be asked again, and that it still runs.
	OnChange func(projectID string, diagnostics bool)
}

const (
	// A server that is not asked anything for this long is stopped. Starting it again is cheap,
	// and its memory does not shrink while it waits.
	idleTime = 5 * time.Minute
	// Each server can use hundreds of megabytes.
	maxServers = 3
	// A server that uses more than this, with what it runs, is stopped. Only Linux tells.
	maxMemory  = 3 << 30
	checkEvery = 2 * time.Second
	// A server that fails is not started again right away, so that a page that keeps asking does not
	// keep starting programs.
	firstRetry = 5 * time.Second
	lastRetry  = 5 * time.Minute
)

type failure struct {
	message string
	count   int
	until   time.Time
}

// Manager keeps what the user allows, and runs the servers for it: at most one for each project and
// language, only while they are used.
type Manager struct {
	cfg Config

	// Variables for the tests.
	idle, check time.Duration
	servers     int
	memory      int64

	mu       sync.Mutex
	grants   map[string]grant // by the ID of the project
	warning  string
	running  map[key]*server
	failures map[key]failure
	closed   bool
	// stopping counts the servers that are being stopped, and the janitor.
	stopping sync.WaitGroup
	// quit ends the janitor, which runs once there is a server.
	quit    chan struct{}
	janitor bool
}

// NewManager reads what the user has allowed. It starts nothing.
func NewManager(cfg Config) *Manager {
	m := &Manager{
		cfg: cfg, idle: idleTime, check: checkEvery, servers: maxServers, memory: maxMemory,
		running: map[key]*server{}, failures: map[key]failure{}, quit: make(chan struct{}),
	}
	m.grants, m.warning = loadGrants(cfg.Folder)
	return m
}

func (m *Manager) changed(projectID string) {
	if m.cfg.OnChange != nil {
		m.cfg.OnChange(projectID, false)
	}
}

// project returns the folder of a project of this computer, and a finder of programs for it.
func (m *Manager) project(id string) (string, finder, error) {
	var folder string
	var others []string
	for _, p := range m.cfg.Projects() {
		if p.ID == id {
			folder = p.Path
		} else {
			others = append(others, p.Path)
		}
	}
	if !filepath.IsAbs(folder) {
		return "", finder{}, lsp.ErrNoProject
	}
	return folder, newFinder(m.cfg.Env, folder, others), nil
}

// allows reports whether the user has allowed a program for a project in a folder. The lock is held.
func (m *Manager) allows(projectID, folder string, program lsp.Program) bool {
	g, ok := m.grants[projectID]
	return ok && g.Folder == folder && program.Path != "" && slices.Contains(g.Programs, program)
}

// Status tells what could run for a project, what the user has allowed, and what runs.
func (m *Manager) Status(projectID string) (lsp.Status, error) {
	folder, find, err := m.project(projectID)
	if err != nil {
		return lsp.Status{}, err
	}
	out := lsp.Status{Folder: folder, Servers: []lsp.Server{}}
	for _, l := range lsp.Languages {
		program, problem := find.find(l)
		s := lsp.Server{Language: l.ID, Name: l.Name, Program: program, Problem: problem, State: lsp.Off}
		s.Extensions = slices.Sorted(maps.Keys(l.Extensions))
		m.mu.Lock()
		out.Warning = m.warning
		if m.allows(projectID, folder, program) {
			k := key{projectID, l.ID}
			s.Allowed, s.State = true, lsp.Stopped
			if r := m.running[k]; r != nil && r.running {
				s.State = lsp.Running
			} else if r != nil {
				s.State = lsp.Starting
			} else if f, ok := m.failures[k]; ok {
				s.State, s.Error = lsp.Failed, f.message
			}
		}
		m.mu.Unlock()
		out.Servers = append(out.Servers, s)
	}
	return out, nil
}

// Allow sets what may run for a project, in the place of what was allowed before. Only the app window
// may call it, for the user: nothing that an agent or another computer reaches. folder and programs are
// the ones of the Status that the user saw: if either is not so any more, the user has to look again.
// Without programs, support is off.
func (m *Manager) Allow(projectID, folder string, programs []lsp.Program) error {
	if len(programs) == 0 {
		return m.TurnOff(projectID)
	}
	now, find, err := m.project(projectID)
	if err != nil {
		return err
	}
	if now != folder {
		return fmt.Errorf("The folder of the project has changed to %s. Check again.", now)
	}
	seen := map[string]bool{}
	for _, p := range programs {
		l, ok := lsp.LanguageByID(p.Language)
		if !ok || seen[p.Language] {
			return lsp.ErrUnsupported
		}
		seen[p.Language] = true
		switch found, problem := find.find(l); {
		case problem != "":
			return errors.New(problem)
		case found != p:
			return fmt.Errorf("The program for %s has changed to %s. Check again.", l.Name, found.Path)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errClosed
	}
	list := maps.Clone(m.grants)
	list[projectID] = grant{Folder: folder, Programs: slices.Clone(programs)}
	if err := saveGrants(m.cfg.Folder, list); err != nil {
		return fmt.Errorf("Cannot save that language support is on: %w", err)
	}
	m.grants, m.warning = list, ""
	for k, s := range m.running {
		if k.project == projectID && !m.allows(projectID, s.folder, s.program) {
			m.stopLocked(s)
		}
	}
	m.forgetFailuresLocked(projectID)
	go m.changed(projectID)
	return nil
}

// TurnOff takes the permission of a project back, and stops its servers.
func (m *Manager) TurnOff(projectID string) error {
	m.mu.Lock()
	var stopped []*server
	err := m.revokeLocked(projectID)
	for k, s := range m.running {
		if k.project == projectID {
			stopped = append(stopped, s)
			m.stopLocked(s)
		}
	}
	m.forgetFailuresLocked(projectID)
	m.mu.Unlock()
	for _, s := range stopped {
		<-s.done
	}
	m.changed(projectID)
	return err
}

// revokeLocked takes away what is allowed for projects, at once, also if that cannot be saved.
func (m *Manager) revokeLocked(projectIDs ...string) error {
	list := maps.Clone(m.grants)
	for _, id := range projectIDs {
		delete(list, id)
	}
	if len(list) == len(m.grants) {
		return nil
	}
	m.grants = list
	if err := saveGrants(m.cfg.Folder, list); err != nil {
		// Without the key, the list from before allows nothing when FoxTerm starts again.
		_ = os.Remove(filepath.Join(m.cfg.Folder, grantsKeyFile))
		return fmt.Errorf("Language support is off, but this could not be saved: %w", err)
	}
	return nil
}

// Enforce takes the permission back from projects that are gone or have another folder. The app calls
// it when the projects may have changed. It stays gone if the folder is changed back.
func (m *Manager) Enforce() {
	m.mu.Lock()
	// With the lock, so that no permission that is given meanwhile is judged by what was before.
	folders := map[string]string{}
	for _, p := range m.cfg.Projects() {
		folders[p.ID] = p.Path
	}
	var gone []string
	for id, g := range m.grants {
		if folders[id] != g.Folder {
			gone = append(gone, id)
		}
	}
	_ = m.revokeLocked(gone...)
	for k, s := range m.running {
		if folders[k.project] != s.folder {
			m.stopLocked(s)
		}
	}
	m.mu.Unlock()
	for _, id := range gone {
		m.changed(id)
	}
}

// Stop stops the servers of a project, or all of them without one. The page calls it when the files
// panel is closed. What the user has allowed stays.
func (m *Manager) Stop(projectID string) {
	m.mu.Lock()
	stopped := map[*server]string{}
	for k, s := range m.running {
		if projectID == "" || k.project == projectID {
			stopped[s] = k.project
			m.stopLocked(s)
		}
	}
	// So that the user can try again at once.
	m.forgetFailuresLocked(projectID)
	m.mu.Unlock()
	for s, id := range stopped {
		<-s.done
		m.changed(id)
	}
}

// Close stops all servers, and starts none any more. It returns once they have ended.
func (m *Manager) Close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		close(m.quit)
		for _, s := range m.running {
			m.stopLocked(s)
		}
	}
	m.mu.Unlock()
	m.stopping.Wait()
}

func (m *Manager) forgetFailuresLocked(projectID string) {
	maps.DeleteFunc(m.failures, func(k key, _ failure) bool { return projectID == "" || k.project == projectID })
}

// stopLocked takes a server out of use, and ends it in the background.
func (m *Manager) stopLocked(s *server) {
	if m.running[s.key] == s {
		delete(m.running, s.key)
	}
	m.stopping.Add(1)
	go func() {
		defer m.stopping.Done()
		s.stop()
	}()
}

// drop stops a server that has failed, unless it was stopped on purpose.
func (m *Manager) drop(s *server, why error) {
	stopped := s.isStopped()
	m.mu.Lock()
	if m.running[s.key] != s || stopped {
		m.mu.Unlock()
		return
	}
	f := m.failures[s.key]
	if time.Since(f.until) > lastRetry {
		f.count = 0
	}
	f.count++
	f.message = why.Error()
	f.until = time.Now().Add(min(firstRetry<<min(f.count-1, 10), lastRetry))
	m.failures[s.key] = f
	m.stopLocked(s)
	m.mu.Unlock()
	m.changed(s.key.project)
}

// acquire returns the server of a language for a project, which it starts if there is none. The caller
// releases it, and waits until it is ready.
func (m *Manager) acquire(projectID string, l lsp.LanguageServer) (*server, error) {
	folder, find, err := m.project(projectID)
	if err != nil {
		return nil, err
	}
	// Looked up every time, because the program that runs must still be the one that the user saw.
	program, problem := find.find(l)

	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.grants[projectID]
	switch {
	case m.closed:
		return nil, errClosed
	case !ok || g.Folder != folder || !slices.ContainsFunc(g.Programs, func(p lsp.Program) bool { return p.Language == l.ID }):
		return nil, lsp.ErrNotAllowed
	case problem != "":
		return nil, errors.New(problem)
	case !m.allows(projectID, folder, program):
		return nil, errors.New("The program of the language server is not the one that you allowed. Turn on language support again.")
	}

	k := key{projectID, l.ID}
	s := m.running[k]
	if s != nil && (s.folder != folder || s.program != program) {
		m.stopLocked(s)
		s = nil
	}
	if s == nil {
		if f, ok := m.failures[k]; ok && time.Now().Before(f.until) {
			return nil, errors.New(f.message)
		}
		dir, err := realpath.Resolve(folder)
		if err != nil {
			return nil, fmt.Errorf("The folder no longer exists: %s", folder)
		}
		var oldest *server
		if len(m.running) >= m.servers {
			for _, other := range m.running {
				if other.users == 0 && (oldest == nil || other.used.Before(oldest.used)) {
					oldest = other
				}
			}
			if oldest == nil {
				return nil, errors.New("Too many language servers are busy. Try again.")
			}
			m.stopLocked(oldest)
			go m.changed(oldest.key.project)
		}
		s = newServer(k, program, folder, dir)
		m.running[k] = s
		if !m.janitor {
			m.janitor = true
			m.stopping.Add(1)
			go m.watch()
		}
		m.stopping.Add(1)
		go m.start(s, find.serverEnv(program), oldest)
	}
	s.users++
	s.used = time.Now()
	return s, nil
}

func (m *Manager) release(s *server) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.users--
	s.used = time.Now()
}

func (m *Manager) start(s *server, env []string, before *server) {
	defer m.stopping.Done()
	// So that no more than the limit run at a time.
	if before != nil {
		<-before.done
	}
	m.changed(s.key.project)
	asked := func(method string) {
		if method == "workspace/diagnostic/refresh" && m.cfg.OnChange != nil {
			m.cfg.OnChange(s.key.project, true)
		}
	}
	s.startErr = s.start(env, asked, func(err error) {
		// Not on the goroutine of the connection, which the caller may be waiting for.
		go m.drop(s, err)
	})
	if s.startErr != nil {
		m.drop(s, s.startErr)
		close(s.ready)
		return
	}
	m.mu.Lock()
	s.running = true
	if m.running[s.key] == s {
		delete(m.failures, s.key)
	}
	m.mu.Unlock()
	close(s.ready)
	m.changed(s.key.project)
}

// watch stops the servers that are not used any more, or that use too much memory.
func (m *Manager) watch() {
	defer m.stopping.Done()
	ticker := time.NewTicker(m.check)
	defer ticker.Stop()
	for {
		select {
		case <-m.quit:
			return
		case <-ticker.C:
		}
		var idle []string
		var busy []*server
		m.mu.Lock()
		for _, s := range m.running {
			switch {
			case s.users == 0 && time.Since(s.used) > m.idle:
				m.stopLocked(s)
				idle = append(idle, s.key.project)
			default:
				busy = append(busy, s)
			}
		}
		m.mu.Unlock()
		for _, id := range idle {
			m.changed(id)
		}
		for _, s := range busy {
			s.mu.Lock()
			pid := s.pid
			s.mu.Unlock()
			if pid > 0 && groupMemory(pid) > m.memory {
				m.drop(s, fmt.Errorf("The language server was stopped, because it used more than %d MB of memory.", m.memory>>20))
			}
		}
	}
}
