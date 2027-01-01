package sessions_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/socket"
	"foxterm/internal/usecase/sessions"
)

// This test binary is also the CLIs and their hooks.
func init() { sessions.ActAsProgram = fakecli.Run }

type app struct {
	t *testing.T
	*sessions.Manager
	cwd string
	mu  sync.Mutex
	// ended has the last state of every terminal whose program has ended, also if it is removed by now.
	ended map[string]session.Info
}

func newApp(t *testing.T, change ...func(*sessions.Config)) *app {
	t.Helper()
	// Removed after the sessions in it have ended, as Windows requires.
	a := &app{t: t, cwd: t.TempDir(), ended: map[string]session.Info{}}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Unix socket paths are limited to about 104 bytes, so t.TempDir can be too long.
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	address := filepath.Join(dir, "s")
	l, ok, err := socket.Listen(address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	cfg := sessions.Config{
		// The folder of Codex has no configuration, so that the one of whoever runs the tests does not count.
		Ports:   local.Ports(agentcli.Config{Hook: []string{exe, "hook"}, Socket: address, Env: append(os.Environ(), fakecli.FastExit, fakecli.Shell, "CODEX_HOME="+dir)}),
		Options: session.Options{Claude: exe, Codex: exe, Shell: exe},
		OnChange: func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			for _, i := range a.terminals() {
				if i.Status == session.Ended {
					a.ended[i.ID] = i
				}
			}
		},
	}
	for _, c := range change {
		c(&cfg)
	}
	a.Manager, err = sessions.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go control.Serve(l, a.Manager, nil, nil, nil, nil, nil, func() {})
	t.Cleanup(func() { a.Shutdown(); l.Close() })
	return a
}

func (a *app) terminals() (out []session.Info) {
	for _, p := range a.Projects() {
		out = append(out, p.Terminals...)
	}
	return out
}

// open starts a terminal and waits until it takes input.
func (a *app) open(kind session.Kind) session.Info {
	a.t.Helper()
	i, err := a.Start(session.StartOptions{Cwd: a.cwd, Kind: kind})
	if err != nil {
		a.t.Fatal(err)
	}
	a.ready(i)
	return i
}

func (a *app) ready(i session.Info) {
	a.t.Helper()
	if i.Kind == session.Shell {
		return
	}
	if got, err := a.WaitReady(a.t.Context(), i.Address()); err != nil || got.Status != session.Idle {
		a.t.Fatal(got.Status, err)
	}
}

// enter types a line as the user.
func (a *app) enter(i session.Info, line string) {
	a.t.Helper()
	if err := a.Input(i.ID, line+"\r", ""); err != nil {
		a.t.Fatal(err)
	}
}

// until reads the terminal until it matches.
func (a *app) until(i session.Info, what string, match func(session.Info) bool) session.Info {
	a.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		for _, got := range a.terminals() {
			if got.ID == i.ID && match(got) {
				return got
			}
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("did not happen: %s: %+v", what, a.terminals())
		}
	}
}

func (a *app) turn(i session.Info, number int, end session.TurnEnd) session.Turn {
	a.t.Helper()
	got := a.until(i, "turn", func(i session.Info) bool { return i.Turn != nil && i.Turn.Number >= number }).Turn
	if got.Number != number || got.End != end || got.ByAgent || got.Ended.Before(got.Started) {
		a.t.Fatalf("turn %+v, want number %d and end %q", got, number, end)
	}
	return *got
}

func hasEnded(i session.Info) bool { return i.Status == session.Ended }

func TestTurnsOfClaude(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	i := a.open(session.Claude)
	if i.Turn != nil {
		t.Fatal(i.Turn)
	}
	// Two turns that end between two reads.
	a.enter(i, "one")
	a.enter(i, "two")
	if got := a.turn(i, 2, session.TurnFinished); got.Started.IsZero() {
		t.Error("no start")
	}
	a.enter(i, "fail")
	a.turn(i, 3, session.TurnFailed)
	a.enter(i, "interrupt")
	a.turn(i, 4, session.TurnInterrupted)

	a.enter(i, "/exit")
	if got := a.until(i, "exit", hasEnded).Turn; got.Number != 4 {
		t.Errorf("an exit is not a failure: %+v", got)
	}
	i, err := a.Open(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.ready(i)
	a.enter(i, "exit") // with an error, during the turn
	if got := a.turn(i, 1, session.TurnFailed); got.Started.IsZero() {
		t.Error("no start")
	}
}

func TestTurnsOfCodex(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	i := a.open(session.Codex)
	a.enter(i, "one")
	a.turn(i, 1, session.TurnFinished)
	a.enter(i, "interrupt")
	a.turn(i, 2, session.TurnInterrupted)

	a.enter(i, "/exit")
	if got := a.until(i, "exit", hasEnded).Turn; got.Number != 2 {
		t.Errorf("an exit is not a failure: %+v", got)
	}
	i, err := a.Open(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.ready(i)
	a.enter(i, "exit") // with an error, between turns
	if got := a.turn(i, 1, session.TurnFailed); !got.Started.IsZero() {
		t.Error("a start without a prompt", got)
	}
}

// A shell has no turns, and a program that FoxTerm ends has not failed.
func TestTurnsAfterClosing(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	shell := a.open(session.Shell)
	a.until(shell, "prompt", func(session.Info) bool {
		v, err := a.Watch(shell.ID, sessions.WatchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		u, err := v.Next(t.Context())
		return err == nil && u.Screen != nil && len(u.Screen.Data) > len(fakecli.Prompt)
	})
	a.enter(shell, "exit")
	if got := a.until(shell, "exit", hasEnded); got.Turn != nil {
		t.Errorf("a shell: %+v", got.Turn)
	}

	// Each one is in a turn.
	busy := func(i session.Info) session.Info {
		t.Helper()
		a.enter(i, "need permission")
		return a.until(i, "permission", func(i session.Info) bool { return i.Status == session.Permission })
	}
	removed, stopped := busy(a.open(session.Claude)), busy(a.open(session.Codex))
	from := session.Origin{Device: "id", Name: "laptop"}
	hungUp, err := a.StartDelegated(from, session.StartOptions{Cwd: a.cwd})
	if err != nil {
		t.Fatal(err)
	}
	a.ready(hungUp)
	hungUp = busy(hungUp)
	shutDown := busy(a.open(session.Claude))

	if err := a.Remove(removed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Manager.Stop(stopped.Address()); err != nil {
		t.Fatal(err)
	}
	d, err := a.DelegatedAt(from.Device, hungUp.Address())
	if err != nil {
		t.Fatal(err)
	}
	if err := d.HangUp(); err != nil {
		t.Fatal(err)
	}
	a.until(hungUp, "hangup", hasEnded)
	a.Shutdown()

	a.mu.Lock()
	defer a.mu.Unlock()
	for what, i := range map[string]session.Info{"Remove": removed, "Stop": stopped, "HangUp": hungUp, "Shutdown": shutDown} {
		if got, ok := a.ended[i.ID]; !ok || got.Turn != nil {
			t.Errorf("%s: ended %t, turn %+v", what, ok, got.Turn)
		}
	}
}
