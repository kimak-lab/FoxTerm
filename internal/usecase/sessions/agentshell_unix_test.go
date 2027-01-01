//go:build !windows

package sessions_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/storage"
	"foxterm/internal/usecase/sessions"
)

// newShells has an app with a real shell, because only that shows how a shell runs programs. asked gets the sessions whose
// questions were answered for the access log.
func newShells(t *testing.T, change ...func(*sessions.Config)) *app {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("there is no bash")
	}
	home := t.TempDir() // without the settings of whoever runs the tests
	return newApp(t, append([]func(*sessions.Config){func(c *sessions.Config) {
		c.Ports = local.Ports(agentcli.Config{Env: []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "PS1=$ "}})
		c.Options.Shell = bash
	}}, change...)...)
}

func (a *app) shell(name string) session.AgentShell {
	a.t.Helper()
	s, err := a.StartShell(a.t.Context(), name, a.cwd)
	if err != nil || s.State != session.ShellReady || !s.Info.ByAgent {
		a.t.Fatal(s, err)
	}
	return s
}

type ran struct {
	session.AgentShell
	err error
}

// ask runs a command, and returns the question about it.
func (a *app) ask(s session.AgentShell, command string, timeout time.Duration) (session.Info, <-chan ran) {
	a.t.Helper()
	done := make(chan ran, 1)
	go func() {
		got, err := a.RunInShell(a.t.Context(), s.Info.Address(), command, timeout)
		done <- ran{got, err}
	}()
	for range 100 {
		select {
		case got := <-done:
			a.t.Fatalf("%s was not asked about: %+v", command, got)
		case <-time.After(20 * time.Millisecond):
		}
		if now, _ := a.AgentShell(s.Info.Address()); now.State == session.ShellConfirm {
			return now.Info, done
		}
	}
	a.t.Fatal("no question")
	return session.Info{}, nil
}

func (a *app) agree(i session.Info) {
	a.t.Helper()
	if err := a.Answer(i.ID, i.ConfirmID, session.Answer{OK: true, Shown: true}); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) exists(name string) bool {
	_, err := os.Stat(filepath.Join(a.cwd, name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.t.Fatal(err)
	}
	return err == nil
}

// The user is asked about each command, also if they have turned that off for the AI CLIs.
func TestShellAlwaysAsks(t *testing.T) {
	t.Parallel()
	a := newShells(t, func(c *sessions.Config) {
		c.SkipConfirm = true
		c.OnAnswer = func(session.Info, bool) { t.Error("no other computer asked") }
	})
	s := a.shell("dev")

	question, done := a.ask(s, "  touch made && echo do''ne ", 10*time.Second)
	if question.Question == nil || question.Question.Text != "touch made && echo do''ne" || question.Question.From != "" {
		t.Fatalf("%+v", question.Question)
	}
	if a.exists("made") {
		t.Fatal("it ran before the user agreed")
	}
	// Enter in the terminal is not an answer, and what is typed there does not become part of the command.
	if err := a.Input(s.Info.ID, "\r", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.Input(s.Info.ID, "touch other; ", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RunInShell(t.Context(), s.Info.Address(), "ls", time.Second); err == nil {
		t.Error("a second question")
	}
	// A window that cannot show the command cannot agree to it.
	if err := a.Answer(question.ID, question.ConfirmID, session.Answer{OK: true}); err == nil {
		t.Error("agreed without seeing it")
	}
	a.agree(question)
	got := <-done
	if got.err != nil || got.State != session.ShellReady || got.Info.Unsent != "" {
		t.Fatalf("%+v", got)
	}
	if screen, err := a.ShellScreen(s.Info.Address(), 0); err != nil || !strings.Contains(screen, "\ndone") {
		t.Errorf("%s %v", screen, err)
	}
	if !a.exists("made") || a.exists("other") {
		t.Error("what ran is not what the user saw")
	}

	question, done = a.ask(s, "touch declined", 10*time.Second)
	if err := a.Answer(question.ID, question.ConfirmID, session.Answer{}); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got.err != nil || !got.Info.Declined || got.State != session.ShellReady || a.exists("declined") {
		t.Errorf("%+v", got)
	}
}

// What a program asks is for the user: nothing of an agent is typed while one runs, also if it started after the question.
func TestShellWithProgram(t *testing.T) {
	t.Parallel()
	a := newShells(t)
	s := a.shell("dev")
	question, done := a.ask(s, `cat > typed`, time.Second)
	a.agree(question)
	if got := <-done; got.err != nil || got.State != session.ShellRunning {
		t.Fatalf("%+v", got)
	}
	if _, err := a.RunInShell(t.Context(), s.Info.Address(), "yes", time.Second); err == nil {
		t.Fatal("an agent may answer a program")
	}
	if now, err := a.WaitShell(t.Context(), s.Info.Address(), 300*time.Millisecond); err != nil || now.State != session.ShellRunning {
		t.Errorf("%+v %v", now, err)
	}
	if err := a.Input(s.Info.ID, "\x04", ""); err != nil {
		t.Fatal(err)
	}
	if now, err := a.WaitShell(t.Context(), s.Info.Address(), 10*time.Second); err != nil || now.State != session.ShellReady {
		t.Fatalf("%+v %v", now, err)
	}

	question, done = a.ask(s, "echo secret", 5*time.Second)
	if err := a.Input(s.Info.ID, "cat > typed\r", ""); err != nil {
		t.Fatal(err)
	}
	for range 100 { // until the program runs
		if a.exists("typed") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if err := a.Answer(question.ID, question.ConfirmID, session.Answer{OK: true, Shown: true}); err == nil {
		t.Fatal("the command is typed into the program")
	}
	if err := a.Input(s.Info.ID, "\x04", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.Answer(question.ID, question.ConfirmID, session.Answer{}); err != nil {
		t.Fatal(err)
	}
	<-done
	if text, err := os.ReadFile(filepath.Join(a.cwd, "typed")); err != nil || len(text) > 0 {
		t.Errorf("%q %v", text, err)
	}

	if now, err := a.WaitShell(t.Context(), s.Info.Address(), 10*time.Second); err != nil || now.State != session.ShellReady {
		t.Fatalf("%+v %v", now, err)
	}
	question, _ = a.ask(s, "sleep 60", time.Second)
	a.agree(question)
	if _, err := a.StopShell(s.Info.Address()); err != nil {
		t.Fatal(err)
	}
	if len(a.AgentShells()) != 0 {
		t.Error("it is still there")
	}
}

// The shells of the user stay out of reach, and the ones of agents are still theirs after a restart.
func TestShellsOfAgentsOnly(t *testing.T) {
	t.Parallel()
	store := storage.At(filepath.Join(t.TempDir(), "projects.json"))
	a := newShells(t, func(c *sessions.Config) { c.Store = store })
	own := a.open(session.Shell)
	s := a.shell("dev")
	address := own.Address()
	for name, err := range map[string]error{
		"run":    second(a.RunInShell(t.Context(), address, "ls", time.Second)),
		"wait":   second(a.WaitShell(t.Context(), address, time.Second)),
		"screen": second(a.ShellScreen(address, 0)),
		"stop":   second(a.StopShell(address)),
		"get":    second(a.AgentShell(address)),
	} {
		if err == nil {
			t.Errorf("%s reaches the shell of the user", name)
		}
	}
	if list := a.AgentShells(); len(list) != 1 || list[0].Info.ID != s.Info.ID || len(a.List()) != 0 {
		t.Errorf("%+v", list)
	}
	// Tools for the AI CLIs find neither.
	if _, err := a.Type(s.Info.Address(), "ls"); err == nil {
		t.Error("an agent may type")
	}
	a.Shutdown()

	b := newShells(t, func(c *sessions.Config) { c.Store = store })
	list := b.AgentShells()
	if len(list) != 1 || list[0].State != session.ShellSaved || list[0].Info.Name != "dev" {
		t.Fatalf("%+v", list)
	}
	if _, err := b.RunInShell(t.Context(), s.Info.Address(), "ls", time.Second); err == nil {
		t.Error("it is not running")
	}
}

func second[T any](_ T, err error) error { return err }

// A prompt can take longer than a moment to come back after Ctrl+C. What is typed before that can be lost, or added to what the
// line had.
func TestShellWithSlowPrompt(t *testing.T) {
	t.Parallel()
	a := newShells(t)
	s := a.shell("dev")
	// Only a builtin waits, so that the shell itself stays in the foreground.
	question, done := a.ask(s, `exec 9<> <(:); PROMPT_COMMAND='read -r -t 0.7 -u 9'`, 10*time.Second)
	a.agree(question)
	if got := <-done; got.err != nil || got.State != session.ShellReady {
		t.Fatalf("%+v", got)
	}
	question, done = a.ask(s, "touch made && echo do''ne", 10*time.Second)
	a.agree(question)
	if got := <-done; got.err != nil || got.State != session.ShellReady || got.Info.Unsent != "" {
		t.Fatalf("%+v", got)
	}
	screen, err := a.ShellScreen(s.Info.Address(), 0)
	if err != nil || strings.Count(screen, "touch made") != 1 || !strings.Contains(screen, "\ndone") || !a.exists("made") {
		t.Errorf("%s %v", screen, err)
	}
}
