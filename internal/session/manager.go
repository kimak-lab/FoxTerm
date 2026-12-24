// Package session menjalankan sesi Claude Code interaktif di dalam PTY.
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

// NamePattern adalah bentuk nama sesi yang sah.
const NamePattern = `^[a-z0-9][a-z0-9-]{0,31}$`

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

type Config struct {
	// Claude adalah path atau nama program claude.
	Claude string
	// Hook adalah awalan perintah hook; ID sesi ditambahkan di belakangnya.
	Hook []string
	Env  []string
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

type StartOptions struct {
	Name           string `json:"name"`
	Cwd            string `json:"cwd"`
	Model          string `json:"model"`
	PermissionMode string `json:"permissionMode"`
}

// Info adalah keadaan sesi pada satu saat.
type Info struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Cwd         string   `json:"cwd"`
	Status      Status   `json:"status"`
	SessionID   string   `json:"sessionId"`
	LastMessage string   `json:"lastMessage"`
	Error       string   `json:"error"`
	Waiting     []string `json:"waiting"`

	events int
}

type session struct {
	id, name, cwd string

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
	sessions []*session
}

func NewManager(cfg Config) *Manager {
	if cfg.OnOutput == nil {
		cfg.OnOutput = func(Output) {}
	}
	if cfg.OnChange == nil {
		cfg.OnChange = func() {}
	}
	cfg.StartTimeout = cmp.Or(cfg.StartTimeout, 15*time.Second)
	return &Manager{cfg: cfg}
}

func (m *Manager) infoLocked(s *session) Info {
	i := Info{
		ID: s.id, Name: s.name, Cwd: s.cwd, Status: s.state.status(), SessionID: s.state.sessionID,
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
	m.cfg.OnChange()
}

func (m *Manager) find(match func(*session) bool) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.sessions, match); i >= 0 {
		return m.sessions[i]
	}
	return nil
}

func (m *Manager) byName(name string) (*session, error) {
	if s := m.find(func(s *session) bool { return s.name == name }); s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("Sesi %q tidak ada.", name)
}

func (m *Manager) byID(id string) (*session, error) {
	if s := m.find(func(s *session) bool { return s.id == id }); s != nil {
		return s, nil
	}
	return nil, errors.New("Sesi sudah ditutup.")
}

func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, len(m.sessions))
	for i, s := range m.sessions {
		out[i] = m.infoLocked(s)
	}
	return out
}

// Start membuka sesi dan langsung kembali tanpa menunggu Claude siap.
func (m *Manager) Start(o StartOptions) (Info, error) {
	if !nameRE.MatchString(o.Name) {
		return Info{}, errors.New("Nama hanya boleh berisi huruf kecil, angka, dan tanda hubung, maksimal 32 karakter.")
	}
	if st, err := os.Stat(o.Cwd); !filepath.IsAbs(o.Cwd) || err != nil || !st.IsDir() {
		return Info{}, fmt.Errorf("Folder kerja harus folder absolut yang sudah ada: %s", o.Cwd)
	}
	if o.Model != "" && !modelRE.MatchString(o.Model) {
		return Info{}, fmt.Errorf("Model tidak valid: %s", o.Model)
	}
	if o.PermissionMode == "" {
		o.PermissionMode = PermissionModes[0]
	}
	if !slices.Contains(PermissionModes, o.PermissionMode) {
		return Info{}, fmt.Errorf("Mode izin tidak valid: %s", o.PermissionMode)
	}

	s := &session{
		id: rand.Text(), name: o.Name, cwd: o.Cwd, state: newState(),
		term: newTerminal(defaultCols, defaultRows), input: newQueue(),
		exit: make(chan struct{}), changed: make(chan struct{}),
	}
	settings, err := m.settings(s.id)
	if err != nil {
		return Info{}, err
	}
	args := []string{"--settings", settings, "--permission-mode", o.PermissionMode}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	s.cmd = exec.Command(m.cfg.Claude, args...)
	s.cmd.Dir = o.Cwd
	s.cmd.Env = append(ChildEnv(m.cfg.Env), "PWD="+o.Cwd)

	// Sesi didaftarkan sebelum hook pertamanya bisa datang.
	m.mu.Lock()
	if slices.ContainsFunc(m.sessions, func(x *session) bool { return x.name == o.Name }) {
		m.mu.Unlock()
		return Info{}, fmt.Errorf("Sesi %q sudah ada.", o.Name)
	}
	s.pty, err = pty.StartWithSize(s.cmd, &pty.Winsize{Cols: defaultCols, Rows: defaultRows})
	if err != nil {
		m.mu.Unlock()
		return Info{}, fmt.Errorf("Claude gagal dijalankan: %w", err)
	}
	m.sessions = append(m.sessions, s)
	info := m.infoLocked(s)
	m.mu.Unlock()

	m.run(s)
	m.cfg.OnChange()
	return info, nil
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
		_ = s.cmd.Wait()
		// Proses cucu bisa menahan PTY tetap terbuka, jadi sisa keluaran tidak ditunggu selamanya.
		select {
		case <-drained:
		case <-time.After(500 * time.Millisecond):
		}
		close(s.exit)
		s.input.close()
		m.update(s, func() { s.dead = true })
	}()
}

// Stop menutup sesi. Percakapannya tetap bisa dibuka dengan claude --resume.
func (m *Manager) Stop(name string) (Info, error) {
	s, err := m.byName(name)
	if err != nil {
		return Info{}, err
	}
	last := m.info(s)
	pid := s.cmd.Process.Pid
	select {
	case <-s.exit:
	default:
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		select {
		case <-s.exit:
		case <-time.After(killTimeout):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			<-s.exit
		}
	}
	m.mu.Lock()
	n := len(m.sessions)
	m.sessions = slices.DeleteFunc(m.sessions, func(x *session) bool { return x == s })
	removed := len(m.sessions) < n
	m.mu.Unlock()
	if removed {
		_ = s.pty.Close()
		_ = s.term.emu.Close()
		m.cfg.OnChange()
	}
	return last, nil
}

// StopAll menutup semua sesi sekaligus.
func (m *Manager) StopAll() {
	var wg sync.WaitGroup
	for _, s := range m.List() {
		wg.Go(func() { _, _ = m.Stop(s.Name) })
	}
	wg.Wait()
}

// Hook mencatat event dari hook Claude Code.
func (m *Manager) Hook(id string, e Event) error {
	s, err := m.byID(id)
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
	return s.term.text(history), nil
}

// Attach menyambungkan UI ke satu sesi. Keluaran berikutnya dikirim lewat OnOutput.
func (m *Manager) Attach(id string) (Screen, error) {
	s, err := m.byID(id)
	if err != nil {
		return Screen{}, err
	}
	return s.term.attach(), nil
}

func (m *Manager) Detach(id string) {
	if s, err := m.byID(id); err == nil {
		s.term.detach()
	}
}

// Input meneruskan ketikan pengguna dari UI. Tidak melewati pagar MCP, karena di sinilah
// pengguna menjawab dialog izin.
func (m *Manager) Input(id, data string) error {
	s, err := m.byID(id)
	if err != nil {
		return err
	}
	s.input.push([]byte(data))
	return nil
}

func (m *Manager) Resize(id string, cols, rows int) error {
	s, err := m.byID(id)
	if err != nil {
		return err
	}
	cols, rows = min(max(cols, 20), 500), min(max(rows, 5), 300)
	s.term.resize(cols, rows)
	return pty.Setsize(s.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}
