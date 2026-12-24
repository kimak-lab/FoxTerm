// Package session mengelola project dan terminalnya: sesi Claude Code interaktif atau shell di dalam PTY.
package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// NamePattern adalah bentuk nama project dan nama terminal yang sah.
const NamePattern = `^[a-z0-9][a-z0-9-]{0,31}$`

// AddressPattern adalah bentuk nama lengkap terminal: project/terminal.
const AddressPattern = `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9-]{0,31}$`

// ModelPattern adalah bentuk alias atau ID model yang sah.
const ModelPattern = `^[A-Za-z0-9][\w.:/\[\]-]*$`

var (
	nameRE  = regexp.MustCompile(NamePattern)
	modelRE = regexp.MustCompile(ModelPattern)

	// PermissionModes adalah mode izin yang boleh dipilih saat membuka sesi.
	PermissionModes = []string{"manual", "plan", "acceptEdits"}
)

const (
	defaultCols, defaultRows = 140, 45

	// Jeda antara teks dan Enter, supaya Claude selesai memproses paste.
	pasteDelay = 300 * time.Millisecond
	// Slash command lokal tidak memicu event, jadi batas tunggunya pendek.
	sendTimeout = 3 * time.Second
	keyDelay    = 200 * time.Millisecond
	killTimeout = 3 * time.Second
	// Keluaran dikumpulkan sebentar supaya UI tidak dibanjiri event kecil.
	flushDelay = 8 * time.Millisecond
)

// Kind adalah jenis program di dalam terminal.
type Kind string

const (
	Claude Kind = "claude"
	// Shell hanya bisa dipakai dari UI. Lewat MCP, shell akan melewati pagar izin.
	Shell Kind = "shell"
)

type Config struct {
	// Claude adalah path atau nama program claude.
	Claude string
	// Hook adalah awalan perintah hook; ID sesi ditambahkan di belakangnya.
	Hook []string
	Env  []string
	// Store adalah berkas daftar project. Bila kosong, daftar tidak disimpan.
	Store string
	// StartTimeout membatasi tunggu di WaitReady; bawaannya 15 detik.
	StartTimeout time.Duration
	// OnOutput dipanggil berurutan per sesi, hanya untuk sesi yang disambungkan ke UI.
	OnOutput func(Output)
	// OnChange dipanggil setiap daftar atau status sesi berubah.
	OnChange func()
}

type Output struct {
	ID   string `json:"id"`
	Seq  uint64 `json:"seq"`
	Data []byte `json:"data"`
}

// StartOptions memilih project lewat ProjectID, atau lewat Cwd bila ProjectID kosong.
type StartOptions struct {
	ProjectID string `json:"projectId"`
	// Kind bawaannya Claude.
	Kind Kind `json:"kind"`
	// Name boleh kosong; namanya lalu dibuat dari jenis terminal.
	Name string `json:"name"`
	// Cwd bawaannya folder project.
	Cwd            string `json:"cwd"`
	Model          string `json:"model"`
	PermissionMode string `json:"permissionMode"`
}

// Info adalah keadaan sesi pada satu saat.
type Info struct {
	// ID berganti setiap kali terminal dibuka lagi.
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
	// Resumable berarti ada percakapan yang bisa dilanjutkan.
	Resumable bool `json:"resumable"`

	events int
}

// Address adalah nama lengkap terminal di MCP.
func (i Info) Address() string { return i.Project + "/" + i.Name }

type session struct {
	id      string
	project *project
	spec    spec

	// Semua kosong pada terminal yang belum dibuka lagi.
	cmd   *exec.Cmd
	pty   *os.File
	term  *terminal
	input *queue
	exit  chan struct{}
	// sending membuat input MCP berurutan, supaya dua teks tidak bercampur.
	sending sync.Mutex

	// Dilindungi Manager.mu.
	state   state
	dead    bool
	changed chan struct{}
}

type Manager struct {
	cfg      Config
	mu       sync.Mutex
	projects []*project
	sessions []*session
	closed   bool

	// saving mengurutkan penulisan berkas dan melindungi stored.
	saving sync.Mutex
	stored []byte
}

// NewManager memuat daftar project yang tersimpan tanpa menjalankan terminalnya.
func NewManager(cfg Config) (*Manager, error) {
	if cfg.OnOutput == nil {
		cfg.OnOutput = func(Output) {}
	}
	if cfg.OnChange == nil {
		cfg.OnChange = func() {}
	}
	cfg.StartTimeout = cmp.Or(cfg.StartTimeout, 15*time.Second)
	m := &Manager{cfg: cfg}
	return m, m.load()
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
	}
	if s.dead {
		i.Status, i.Waiting = Ended, []string{}
	}
	return i
}

func (m *Manager) info(s *session) Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infoLocked(s)
}

// update mengubah satu sesi lalu memberi tahu semua yang menunggu.
func (m *Manager) update(s *session, fn func()) {
	m.mu.Lock()
	fn()
	close(s.changed)
	s.changed = make(chan struct{})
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

// byName mencari sesi Claude untuk MCP. Shell sengaja tidak terlihat dari sini.
func (m *Manager) byName(address string) (*session, error) {
	project, name, _ := strings.Cut(address, "/")
	if s := m.find(func(s *session) bool {
		return s.spec.Kind == Claude && s.project.name == project && s.spec.Name == name
	}); s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("Sesi %q tidak ada. Pakai nama lengkap project/terminal dari tool list.", address)
}

func (m *Manager) byID(id string) (*session, error) {
	if s := m.find(func(s *session) bool { return s.id == id }); s != nil {
		return s, nil
	}
	return nil, errors.New("Terminal sudah ditutup.")
}

// running seperti byID, tetapi menolak terminal yang belum dibuka lagi.
func (m *Manager) running(id string) (*session, error) {
	s, err := m.byID(id)
	if err == nil && s.pty == nil {
		return nil, errors.New("Terminal belum dibuka.")
	}
	return s, err
}

// List mengembalikan sesi Claude saja, untuk MCP.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Info{}
	for _, s := range m.sessions {
		if s.spec.Kind == Claude {
			out = append(out, m.infoLocked(s))
		}
	}
	return out
}

// Busy melaporkan apakah masih ada proses yang berjalan.
func (m *Manager) Busy() bool {
	return m.find(func(s *session) bool { return s.pty != nil && !s.dead }) != nil
}

// Start membuka terminal baru dan langsung kembali tanpa menunggu Claude siap.
func (m *Manager) Start(o StartOptions) (Info, error) {
	m.mu.Lock()
	s, err := m.createLocked(o)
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

func (m *Manager) createLocked(o StartOptions) (*session, error) {
	o.Kind = cmp.Or(o.Kind, Claude)
	var p *project
	if o.ProjectID != "" {
		i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == o.ProjectID })
		if i < 0 {
			return nil, errNoProject
		}
		p = m.projects[i]
		o.Cwd = cmp.Or(o.Cwd, p.path)
	} else {
		p = m.projectAtLocked(o.Cwd)
	}
	isNew := p == nil
	if isNew {
		p = &project{id: rand.Text(), name: m.projectNameLocked(o.Cwd), path: filepath.Clean(o.Cwd)}
	}

	taken := func(name string) bool {
		return slices.ContainsFunc(m.sessions, func(s *session) bool { return s.project == p && s.spec.Name == name })
	}
	if o.Name == "" {
		o.Name = freeName(string(o.Kind), taken)
	} else if taken(o.Name) {
		return nil, fmt.Errorf("Terminal %q sudah ada di project %q.", o.Name, p.name)
	}

	t := spec{Kind: o.Kind, Name: o.Name, Cwd: o.Cwd}
	if o.Kind == Claude {
		t.Model, t.PermissionMode = o.Model, cmp.Or(o.PermissionMode, PermissionModes[0])
	}
	s, err := m.launchLocked(p, t)
	if err != nil {
		return nil, err
	}
	if isNew {
		m.projects = append(m.projects, p)
	}
	m.sessions = append(m.sessions, s)
	return s, nil
}

// Open menjalankan lagi terminal yang tersimpan atau sudah berakhir. Claude melanjutkan
// percakapan terakhirnya; shell mulai dari awal di folder yang sama.
func (m *Manager) Open(id string) (Info, error) {
	old, err := m.byID(id)
	if err != nil {
		return Info{}, err
	}
	if old.pty != nil {
		if m.info(old).Status != Ended {
			return Info{}, errors.New("Terminal masih berjalan.")
		}
		select {
		case <-old.exit:
		case <-time.After(killTimeout):
			return Info{}, errors.New("Proses sebelumnya belum berhenti. Coba lagi sebentar.")
		}
	}

	m.mu.Lock()
	i := slices.Index(m.sessions, old)
	if i < 0 {
		m.mu.Unlock()
		return Info{}, errors.New("Terminal sudah dibuka atau ditutup.")
	}
	s, err := m.launchLocked(old.project, old.specLocked())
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

// Resume adalah Open untuk MCP.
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
	switch t.Kind {
	case Shell:
		return nil
	case Claude:
	default:
		return fmt.Errorf("Jenis terminal tidak dikenal: %s", t.Kind)
	}
	if t.Model != "" && !modelRE.MatchString(t.Model) {
		return fmt.Errorf("Model tidak valid: %s", t.Model)
	}
	if !slices.Contains(PermissionModes, t.PermissionMode) {
		return fmt.Errorf("Mode izin tidak valid: %s", t.PermissionMode)
	}
	return nil
}

// launchLocked menjalankan program terminal. Pemanggil mendaftarkan sesinya sebelum melepas
// Manager.mu, supaya hook pertama tidak datang lebih dulu.
func (m *Manager) launchLocked(p *project, t spec) (*session, error) {
	if m.closed {
		return nil, errors.New("Aplikasi sedang ditutup.")
	}
	if err := t.check(); err != nil {
		return nil, err
	}
	s := &session{
		id: rand.Text(), project: p, spec: t, state: newState(t),
		term: newTerminal(defaultCols, defaultRows), input: newQueue(),
		exit: make(chan struct{}), changed: make(chan struct{}),
	}
	if t.Kind == Shell {
		s.cmd = exec.Command(userShell(m.cfg.Env))
		s.cmd.Env = ShellEnv(m.cfg.Env)
	} else {
		args, err := m.claudeArgs(s.id, t)
		if err != nil {
			return nil, err
		}
		s.cmd = exec.Command(m.cfg.Claude, args...)
		s.cmd.Env = ChildEnv(m.cfg.Env)
	}
	s.cmd.Dir = t.Cwd
	s.cmd.Env = append(s.cmd.Env, "PWD="+t.Cwd)

	var err error
	s.pty, err = pty.StartWithSize(s.cmd, &pty.Winsize{Cols: defaultCols, Rows: defaultRows})
	if err != nil {
		return nil, fmt.Errorf("%s gagal dijalankan: %w", s.cmd.Path, err)
	}
	return s, nil
}

func (m *Manager) claudeArgs(id string, t spec) ([]string, error) {
	settings, err := m.settings(id)
	if err != nil {
		return nil, err
	}
	// Mode izin selalu dikirim: tanpa itu, sesi manual bisa dilanjutkan dalam mode bawaan lain.
	args := []string{"--settings", settings, "--permission-mode", t.PermissionMode}
	if t.Conversation != "" {
		// Claude melanjutkan dengan model terakhir percakapan itu.
		return append(args, "--resume", t.Conversation), nil
	}
	if t.Model != "" {
		args = append(args, "--model", t.Model)
	}
	return args, nil
}

func userShell(env []string) string {
	shell := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok {
			shell = v
		}
	}
	return cmp.Or(shell, "/bin/sh")
}

func (m *Manager) settings(id string) (string, error) {
	hook := map[string]any{"type": "command", "command": m.cfg.Hook[0], "args": append(slices.Clone(m.cfg.Hook[1:]), id), "timeout": 10}
	hooks := map[string]any{}
	for _, e := range HookEvents {
		hooks[e] = []any{map[string]any{"hooks": []any{hook}}}
	}
	b, err := json.Marshal(map[string]any{"hooks": hooks})
	return string(b), err
}

func (m *Manager) run(s *session) {
	notify := make(chan struct{}, 1)
	drained := make(chan struct{})

	go s.input.drain(s.pty)
	go func() { // balasan emulator atas query terminal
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
				select {
				case notify <- struct{}{}:
				default:
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		flush := func() {
			if p, seq := s.term.take(); p != nil {
				m.cfg.OnOutput(Output{ID: s.id, Seq: seq, Data: p})
			}
		}
		for {
			select {
			case <-notify:
				time.Sleep(flushDelay)
				flush()
			case <-s.exit:
				flush()
				return
			}
		}
	}()
	go func() {
		failed := s.cmd.Wait() != nil
		// Proses cucu bisa menahan PTY tetap terbuka, jadi sisa keluaran tidak ditunggu selamanya.
		select {
		case <-drained:
		case <-time.After(500 * time.Millisecond):
		}
		s.input.close()
		// Percakapan bisa sudah dihapus Claude. Pembukaan berikutnya lalu mulai dari awal.
		lost := failed && s.spec.Conversation != "" && strings.Contains(s.term.text(0), "No conversation found")
		m.update(s, func() {
			s.dead = true
			if lost {
				s.state.conversation = ""
			}
		})
		close(s.exit)
	}()
}

// terminate menghentikan proses terminal dan menunggu sampai selesai.
func (s *session) terminate() {
	if s.pty == nil {
		return
	}
	select {
	case <-s.exit:
		return
	default:
	}
	pid := s.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGHUP)
	select {
	case <-s.exit:
	case <-time.After(killTimeout):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-s.exit
	}
}

func (s *session) release() {
	if s.pty != nil {
		_ = s.pty.Close()
		_ = s.term.emu.Close()
	}
}

// remove menghentikan terminal lalu menghapusnya dari project.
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

// Stop menutup sesi atas nama MCP. Percakapannya tetap bisa dibuka dengan claude --resume.
func (m *Manager) Stop(name string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	return m.remove(s), nil
}

// Remove menutup terminal dari UI.
func (m *Manager) Remove(id string) error {
	s, err := m.byID(id)
	if err == nil {
		m.remove(s)
	}
	return err
}

// Shutdown menghentikan semua proses. Terminalnya tetap tersimpan untuk dibuka lagi.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closed = true
	all := slices.Clone(m.sessions)
	m.mu.Unlock()
	each(all, (*session).terminate)
}

// Hook mencatat event dari hook Claude Code.
func (m *Manager) Hook(id string, e Event) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	m.update(s, func() { s.state.apply(e) })
	return nil
}

// Send mengetik teks lalu Enter atas nama MCP.
func (m *Manager) Send(ctx context.Context, name, text string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	s.sending.Lock()
	defer s.sending.Unlock()
	if err := checkSend(m.info(s).Status, text); err != nil {
		return Info{}, err
	}
	text = strings.TrimSpace(text)
	if s.term.mode(2004) {
		text = "\x1b[200~" + text + "\x1b[201~"
	}
	s.input.push([]byte(text))
	time.Sleep(pasteDelay)

	now := m.info(s)
	if now.Status != Idle {
		return Info{}, fmt.Errorf("Status berubah menjadi %s. Teks sudah diketik, tetapi belum dikirim.", now.Status)
	}
	s.input.push([]byte("\r"))
	return m.until(ctx, s, sendTimeout, func(i Info) bool { return i.events > now.events }), nil
}

// Key menekan tombol berurutan atas nama MCP.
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
			return Info{}, fmt.Errorf("Tombol tidak dikenal: %s", n)
		}
		if err := checkKey(m.info(s).Status, n); err != nil {
			return Info{}, err
		}
		seq := k.normal
		if k.app != "" && s.term.mode(1) {
			seq = k.app
		}
		s.input.push([]byte(seq))
		time.Sleep(keyDelay)
	}
	return m.info(s), nil
}

// Wait menunggu sampai sesi selesai bekerja, bertanya, atau butuh izin.
func (m *Manager) Wait(ctx context.Context, name string, timeout time.Duration) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	return m.until(ctx, s, timeout, func(i Info) bool { return i.Status != Working && i.Status != Starting }), nil
}

// WaitReady menunggu Claude siap menerima prompt setelah Start.
func (m *Manager) WaitReady(ctx context.Context, name string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	return m.until(ctx, s, m.cfg.StartTimeout, func(i Info) bool { return i.Status != Starting }), nil
}

// until mengembalikan keadaan terakhir saat kondisi terpenuhi, sesi berakhir, atau waktu habis.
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

// Screen membaca layar sebagai teks polos.
func (m *Manager) Screen(name string, history int) (string, error) {
	s, err := m.byName(name)
	if err != nil {
		return "", err
	}
	if s.term == nil {
		return "", nil
	}
	return s.term.text(history), nil
}

// Attach menyambungkan UI ke satu sesi. Keluaran berikutnya dikirim lewat OnOutput.
func (m *Manager) Attach(id string) (Screen, error) {
	s, err := m.running(id)
	if err != nil {
		return Screen{}, err
	}
	return s.term.attach(), nil
}

func (m *Manager) Detach(id string) {
	if s, err := m.running(id); err == nil {
		s.term.detach()
	}
}

// Input meneruskan ketikan pengguna dari UI. Tidak melewati pagar MCP, karena di sinilah
// pengguna menjawab dialog izin.
func (m *Manager) Input(id, data string) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	s.input.push([]byte(data))
	return nil
}

func (m *Manager) Resize(id string, cols, rows int) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	cols, rows = min(max(cols, 20), 500), min(max(rows, 5), 300)
	s.term.resize(cols, rows)
	return pty.Setsize(s.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}
