// Package checks runs the checks that the user has set for projects, and knows whether their results still count.
//
// A check runs what is in the folder with all rights of the user, and an agent may have just written that. So only the user
// starts one, in the app window: nothing that agents or other computers reach may use this package. The commands stay out of
// session.Project, which others get too.
package checks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"foxterm/internal/domain/checks"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/store"
)

// closeTimeout is how long Close waits for the commands that it has ended.
const closeTimeout = 3 * time.Second

type Config struct {
	// File keeps the settings of the projects.
	File   store.File
	Runner checks.Runner
	// Folders and Projects are the ones of this computer.
	Folders  session.Folders
	Projects func() []session.Project
	// Locked returns why nobody may use FoxTerm now, or nil.
	Locked func() error
	// OnChange is called when Overview may return something else. It must return at once.
	OnChange func()
	// Minute is how long a minute of the settings is. Only tests change it.
	Minute time.Duration
}

type run struct {
	project, folder, command string
	state                    checks.State
	stale                    bool
	code                     int
	started, ended           time.Time
	// turns has how many turns of each session had ended when the check was started.
	turns   map[string]int
	out     *tail
	process checks.Process
	limit   *time.Timer
	// stopped is why FoxTerm has ended the command, or "".
	stopped checks.State
}

// Service has the checks of this computer. A nil one does nothing when it is told about something.
type Service struct {
	cfg Config
	// looking keeps the order of what Projects returns. It is locked before mu, and held while Projects is called.
	looking sync.Mutex

	mu       sync.Mutex
	settings map[string]checks.Settings
	// broken is why the settings could not be read. They are not written then.
	broken error
	// runs has the last check of each folder.
	runs    map[string]*run
	closed  bool
	running sync.WaitGroup
}

type saved struct {
	Projects map[string]checks.Settings `json:"projects"`
}

func New(cfg Config) *Service {
	if cfg.Minute == 0 {
		cfg.Minute = time.Minute
	}
	s := &Service{cfg: cfg, settings: map[string]checks.Settings{}, runs: map[string]*run{}}
	body, err := cfg.File.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	if err != nil {
		s.broken = err
		return s
	}
	var file saved
	if err := json.Unmarshal(body, &file); err != nil {
		to, moved := cfg.File.SetAside()
		log.Printf("the checks of the projects are corrupt, moved to %s: %v", to, err)
		s.broken = moved
		return s
	}
	for id, c := range file.Projects {
		if c, err := c.Tidy(); err == nil && c.Command != "" {
			s.settings[id] = c
		}
	}
	return s
}

func (s *Service) keepLocked(next map[string]checks.Settings) error {
	err := s.broken
	if err == nil {
		var body []byte
		if body, err = json.MarshalIndent(saved{next}, "", "  "); err == nil {
			err = s.cfg.File.Write(body)
		}
	}
	if err != nil {
		return fmt.Errorf("Cannot save the check: %w", err)
	}
	s.settings = next
	return nil
}

// Save sets the check of a project, or removes it if there is no command. Results of another command are gone then.
func (s *Service) Save(projectID string, c checks.Settings) error {
	if err := s.cfg.Locked(); err != nil {
		return err
	}
	c, err := c.Tidy()
	if err != nil {
		return err
	}
	s.looking.Lock()
	defer s.looking.Unlock()
	if !slices.ContainsFunc(s.cfg.Projects(), func(p session.Project) bool { return p.ID == projectID }) {
		return errors.New("The project has been removed.")
	}
	s.mu.Lock()
	before := s.settings[projectID]
	next := maps.Clone(s.settings)
	if c.Command == "" {
		delete(next, projectID)
	} else {
		next[projectID] = c
	}
	err = s.keepLocked(next)
	if err == nil && c.Command != before.Command {
		s.dropLocked(func(r *run) bool { return r.project == projectID })
	}
	s.mu.Unlock()
	if err == nil {
		s.cfg.OnChange()
	}
	return err
}

// ProjectRemoved forgets the check of a project that is gone.
func (s *Service) ProjectRemoved(projectID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.dropLocked(func(r *run) bool { return r.project == projectID })
	if _, ok := s.settings[projectID]; ok {
		next := maps.Clone(s.settings)
		delete(next, projectID)
		if err := s.keepLocked(next); err != nil {
			log.Printf("cannot forget the check of a project: %v", err)
		}
	}
	s.mu.Unlock()
	s.cfg.OnChange()
}

// dropLocked forgets results, and ends the checks that still run.
func (s *Service) dropLocked(which func(*run) bool) (dropped bool) {
	for folder, r := range s.runs {
		if which(r) {
			r.stopLocked(checks.Canceled)
			delete(s.runs, folder)
			dropped = true
		}
	}
	return dropped
}

func (r *run) stopLocked(why checks.State) {
	if r.state == checks.Running && r.stopped == "" {
		r.stopped = why
		r.process.Kill()
	}
}

// place is where a session works, with links followed.
func (s *Service) place(i session.Info) string {
	if real, err := s.cfg.Folders.Resolve(i.Cwd); err == nil {
		return real
	}
	return i.Cwd
}

// checked reports whether a session can have a check. The ones that an agent on another computer has opened cannot.
func checked(i session.Info) bool { return i.Kind.IsAgent() && i.Origin == nil }

// find returns a session that can have a check.
func find(list []session.Project, terminal string) (session.Info, error) {
	for _, p := range list {
		for _, i := range p.Terminals {
			if i.ID == terminal && checked(i) {
				return i, nil
			}
		}
	}
	return session.Info{}, errors.New("The terminal is already closed.")
}

// Run starts the check in the folder of a session.
func (s *Service) Run(terminal string) error {
	if err := s.cfg.Locked(); err != nil {
		return err
	}
	if err := s.start(terminal); err != nil {
		return err
	}
	s.cfg.OnChange()
	return nil
}

func (s *Service) start(terminal string) error {
	s.looking.Lock()
	defer s.looking.Unlock()
	projects := s.cfg.Projects()
	i, err := find(projects, terminal)
	if err != nil {
		return err
	}
	if err := s.cfg.Folders.Check(i.Cwd); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.settings[i.ProjectID]
	folder := s.place(i)
	switch last := s.runs[folder]; {
	case !ok:
		return checks.ErrNoCheck
	case s.closed:
		return errors.New("FoxTerm is closing.")
	case last != nil && last.state == checks.Running:
		return errors.New("The check is already running in this folder.")
	}
	r := &run{
		project: i.ProjectID, folder: folder, command: c.Command, state: checks.Running, started: time.Now(),
		turns: map[string]int{}, out: &tail{},
	}
	s.eachIn(projects, folder, func(i session.Info) { r.turns[i.ID] = turns(i) })
	r.stale = s.workedIn(projects, r)
	if r.process, err = s.cfg.Runner.Start(i.Cwd, c.Command, r.out); err != nil {
		return fmt.Errorf("Cannot run the check: %w", err)
	}
	s.runs[folder] = r
	r.limit = time.AfterFunc(time.Duration(c.Minutes)*s.cfg.Minute, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		r.stopLocked(checks.TimedOut)
	})
	s.running.Go(func() { s.wait(r) })
	return nil
}

func (s *Service) wait(r *run) {
	code, err := r.process.Wait()
	r.limit.Stop()
	s.mu.Lock()
	r.ended, r.code = time.Now(), code
	switch {
	case err == nil && code == 0:
		r.state = checks.Passed
	case r.stopped != "":
		r.state = r.stopped
	default:
		r.state = checks.Failed
	}
	s.mu.Unlock()
	if err != nil {
		log.Printf("cannot tell how a check has ended: %v", err)
	}
	s.cfg.OnChange()
}

// Cancel ends the check in the folder of a session, if one runs. It also works while FoxTerm is locked.
func (s *Service) Cancel(terminal string) error {
	r, err := s.of(terminal)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r != nil {
		r.stopLocked(checks.Canceled)
	}
	return nil
}

// Output returns what the last check in the folder of a session has written so far.
func (s *Service) Output(terminal string) (checks.Output, error) {
	if err := s.cfg.Locked(); err != nil {
		return checks.Output{}, err
	}
	r, err := s.of(terminal)
	if err != nil || r == nil {
		return checks.Output{}, err
	}
	body, cut := r.out.read()
	return checks.Output{Text: checks.Clean(body), Cut: cut}, nil
}

func (s *Service) of(terminal string) (*run, error) {
	i, err := find(s.cfg.Projects(), terminal)
	if err != nil {
		return nil, err
	}
	folder := s.place(i)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[folder], nil
}

// Overview returns the settings and results of all projects.
func (s *Service) Overview() checks.Overview {
	projects := s.cfg.Projects()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := checks.Overview{Projects: maps.Clone(s.settings), Results: []checks.Result{}}
	if len(s.runs) == 0 {
		return out
	}
	terminals := map[string][]string{}
	for _, p := range projects {
		for _, i := range p.Terminals {
			if checked(i) {
				folder := s.place(i)
				terminals[folder] = append(terminals[folder], i.ID)
			}
		}
	}
	for _, folder := range slices.Sorted(maps.Keys(s.runs)) {
		r := s.runs[folder]
		if len(terminals[folder]) == 0 {
			continue
		}
		out.Results = append(out.Results, checks.Result{
			ProjectID: r.project, Terminals: terminals[folder], Command: r.command, State: r.state, Stale: r.stale, Code: r.code,
			Started: r.started, Ended: r.ended,
		})
	}
	return out
}

// SessionsChanged looks for turns that make a result stale, and for results that no session shows anymore.
func (s *Service) SessionsChanged() {
	if s == nil {
		return
	}
	s.mu.Lock()
	none := len(s.runs) == 0
	s.mu.Unlock()
	if none {
		return
	}
	s.looking.Lock()
	defer s.looking.Unlock()
	projects := s.cfg.Projects()
	s.mu.Lock()
	changed := false
	for _, r := range s.runs {
		if !r.stale && s.workedIn(projects, r) {
			r.stale, changed = true, true
		}
	}
	changed = s.dropLocked(func(r *run) bool {
		shown := false
		s.eachIn(projects, r.folder, func(i session.Info) { shown = shown || checked(i) && session.SamePath(s.place(i), r.folder) })
		return !shown
	}) || changed
	s.mu.Unlock()
	if changed {
		s.cfg.OnChange()
	}
}

// eachIn calls f for every session of an AI CLI that works on files in a folder: there, in a folder of it, or in one that has it.
func (s *Service) eachIn(projects []session.Project, folder string, f func(session.Info)) {
	for _, p := range projects {
		for _, i := range p.Terminals {
			if !i.Kind.IsAgent() {
				continue
			}
			if place := s.place(i); session.InFolder(place, folder) || session.InFolder(folder, place) {
				f(i)
			}
		}
	}
}

// workedIn reports whether an agent works on the files of a check, or has since it was started.
func (s *Service) workedIn(projects []session.Project, r *run) (worked bool) {
	s.eachIn(projects, r.folder, func(i session.Info) {
		inTurn := i.Status == session.Working || i.Status == session.Permission || i.Status == session.Question
		worked = worked || inTurn || turns(i) > r.turns[i.ID]
	})
	return worked
}

func turns(i session.Info) int {
	if i.Turn == nil {
		return 0
	}
	return i.Turn.Number
}

// Close ends all checks, and starts none after that.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for _, r := range s.runs {
		r.stopLocked(checks.Canceled)
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeTimeout):
	}
}

// tail keeps the end of what is written to it.
type tail struct {
	mu   sync.Mutex
	body []byte
	cut  bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.body = append(t.body, p...)
	// Not each time, because that would copy all of it for every line.
	if len(t.body) > 2*checks.MaxOutput {
		t.trimLocked()
	}
	return len(p), nil
}

func (t *tail) trimLocked() {
	if extra := len(t.body) - checks.MaxOutput; extra > 0 {
		t.body, t.cut = append([]byte(nil), t.body[extra:]...), true
	}
}

func (t *tail) read() (body []byte, cut bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.trimLocked()
	return slices.Clone(t.body), t.cut
}
