package sessions

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"foxterm/internal/domain/session"
)

// An agent on this computer can open shells of its own, if the user has turned that on. It never gets to the shells of the
// user, and it cannot type: it can only ask the user to run a command, each time, whatever the user has chosen for the AI
// CLIs. Nothing is typed while a program runs, because that could be the answer to a question that only the user may answer,
// such as for a password.

const (
	// quietTime is how long a shell without a program must show nothing new before it counts as ready.
	quietTime = 400 * time.Millisecond
	shellPoll = 100 * time.Millisecond
	// shellStart limits the wait for the first prompt.
	shellStart = 5 * time.Second
	// clearTime limits the wait for the prompt to come back after Ctrl+C.
	clearTime = 3 * time.Second
)

var errShellBusy = errors.New("A program is running in this shell, and only the user may answer it. Wait until the shell is ready, or stop it.")

// agentShell finds a shell that an agent has opened. For the one of the user, the answer is the same as for one that does not exist.
func (m *Manager) agentShell(address string) (*record, error) {
	project, name, _ := strings.Cut(address, "/")
	if s := m.find(func(s *record) bool { return s.isAgentShell() && s.project.name == project && s.spec.Name == name }); s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("There is no shell %q that an agent has opened.", address)
}

func (s *record) isAgentShell() bool { return s.spec.Kind == session.Shell && s.spec.ByAgent }

// atPromptLocked reports whether the shell itself takes the input, and not a program in it. If that is not known, it is false.
func (s *record) atPromptLocked() bool { return s.pty != nil && !s.dead && s.pty.AtPrompt() }

func (m *Manager) agentShellLocked(s *record) session.AgentShell {
	out := session.AgentShell{Info: m.infoLocked(s), State: session.ShellRunning}
	switch status := out.Info.Status; {
	case status == session.Confirm:
		out.State = session.ShellConfirm
	case status == session.Ended:
		out.State = session.ShellEnded
	case status == session.Saved:
		out.State = session.ShellSaved
	case !s.delivering && s.atPromptLocked():
		out.State = session.ShellReady
		s.term.atPrompt()
	}
	return out
}

func (m *Manager) agentShellInfo(s *record) session.AgentShell {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.agentShellLocked(s)
}

// AgentShells returns the shells that agents have opened.
func (m *Manager) AgentShells() []session.AgentShell {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []session.AgentShell
	for _, s := range m.sessions {
		if s.isAgentShell() {
			out = append(out, m.agentShellLocked(s))
		}
	}
	return out
}

// AgentShell returns one of them by its full name.
func (m *Manager) AgentShell(address string) (session.AgentShell, error) {
	if err := m.Locked(); err != nil {
		return session.AgentShell{}, err
	}
	s, err := m.agentShell(address)
	if err != nil {
		return session.AgentShell{}, err
	}
	return m.agentShellInfo(s), nil
}

// StartShell opens a shell for an agent, and waits a moment for its prompt.
func (m *Manager) StartShell(ctx context.Context, name, cwd string) (session.AgentShell, error) {
	if err := m.Locked(); err != nil {
		return session.AgentShell{}, err
	}
	m.mu.Lock()
	s, err := m.createLocked(session.StartOptions{Kind: session.Shell, Name: name, Cwd: cwd}, nil, nil)
	if err != nil {
		m.mu.Unlock()
		return session.AgentShell{}, err
	}
	s.spec.ByAgent = true
	m.mu.Unlock()
	m.run(s)
	m.changed()
	return m.untilReady(ctx, s, shellStart), nil
}

// RunInShell asks the user to run a command in a shell that an agent has opened, and then waits until it is done. If the user
// takes too long, the question stays open. If the command does, it goes on.
func (m *Manager) RunInShell(ctx context.Context, address, command string, timeout time.Duration) (session.AgentShell, error) {
	if err := m.Locked(); err != nil {
		return session.AgentShell{}, err
	}
	s, err := m.agentShell(address)
	if err != nil {
		return session.AgentShell{}, err
	}
	command = strings.TrimSpace(command)
	if err := session.CheckCommand(command); err != nil {
		return session.AgentShell{}, err
	}
	m.mu.Lock()
	switch state := m.agentShellLocked(s).State; {
	case state == session.ShellConfirm:
		err = errors.New("The user has not answered about the last command yet. Only the user may do that.")
	case state == session.ShellEnded || state == session.ShellSaved:
		err = errors.New("The shell is not running. Stop it and start another one, or ask the user to open it again.")
	case state != session.ShellReady:
		err = errShellBusy
	default:
		err = s.agentMayLocked()
	}
	if err == nil {
		s.submission, s.confirmID, s.unsent = asking, rand.Text(), ""
		s.question = &session.SendQuestion{Text: command}
		s.changedLocked()
	}
	m.mu.Unlock()
	if err != nil {
		return session.AgentShell{}, err
	}
	m.changed()
	i := m.until(ctx, s, confirmTimeout, func(i session.Info) bool { return i.Status != session.Confirm })
	if i.Status == session.Confirm || i.Declined {
		return m.agentShellInfo(s), nil
	}
	return m.untilReady(ctx, s, timeout), nil
}

// WaitShell waits until the last command in a shell that an agent has opened is done, also for the user to answer about it.
func (m *Manager) WaitShell(ctx context.Context, address string, timeout time.Duration) (session.AgentShell, error) {
	if err := m.Locked(); err != nil {
		return session.AgentShell{}, err
	}
	s, err := m.agentShell(address)
	if err != nil {
		return session.AgentShell{}, err
	}
	return m.untilReady(ctx, s, timeout), nil
}

// untilReady returns the latest state once no program runs and the output has stopped, the shell has ended, or time runs out.
// Nothing tells FoxTerm when a program ends, so this looks again and again.
func (m *Manager) untilReady(ctx context.Context, s *record, timeout time.Duration) session.AgentShell {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(shellPoll)
	defer tick.Stop()
	var since time.Time // when it was first seen without a program
	for {
		now := m.agentShellInfo(s)
		switch now.State {
		case session.ShellEnded, session.ShellSaved:
			return now
		case session.ShellReady:
			since = cmp.Or(since, time.Now())
			// A shell that has shown nothing yet is still starting.
			if last := s.term.lastOutput(); !last.IsZero() && time.Since(since) >= quietTime && time.Since(last) >= quietTime {
				return now
			}
		default:
			since = time.Time{}
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			return now
		case <-ctx.Done():
			return now
		}
	}
}

// ShellScreen reads the screen of a shell that an agent has opened.
func (m *Manager) ShellScreen(address string, history int) (string, error) {
	if err := m.Locked(); err != nil {
		return "", err
	}
	s, err := m.agentShell(address)
	if err != nil {
		return "", err
	}
	return s.text(history), nil
}

// StopShell closes a shell that an agent has opened, with everything that runs in it.
func (m *Manager) StopShell(address string) (session.Info, error) {
	s, err := m.agentShell(address)
	if err != nil {
		return session.Info{}, err
	}
	return m.remove(s), nil
}

// runCommandLocked starts typing a command, now that the user has agreed.
func (m *Manager) runCommandLocked(s *record, a session.Answer) error {
	switch {
	case !a.Shown:
		return errors.New("This version of FoxTerm cannot show the text that would be sent. Update it on this computer.")
	case !s.atPromptLocked():
		return errors.New("A program is running in this shell now, and the command would be typed into it. End the program first.")
	}
	command := s.question.Text
	s.typingLocked()
	go m.deliverCommand(s, command)
	return nil
}

// deliverCommand types a command into a shell and presses Enter. What the user types meanwhile comes after that. Each step is
// only done if no program has started since.
func (m *Manager) deliverCommand(s *record, command string) {
	s.sending.Lock()
	defer s.sending.Unlock()
	step := func(keys string, wait time.Duration) bool {
		m.mu.Lock()
		ok := s.atPromptLocked()
		if ok {
			s.input.push([]byte(keys))
		}
		m.mu.Unlock()
		if ok {
			time.Sleep(wait)
		}
		return ok
	}
	unsent := session.Withdrawn
	// What is typed there already would become part of the command. If that was just now, the shell may only be about to read it
	// when Ctrl+C comes, and some of it can stay. So there is another one once the shell waits at its prompt.
	empty := true
	for n := 0; empty && n < 2; n++ {
		before := time.Now()
		empty = step("\x03", keyDelay) && s.term.cleared(before)
		if !s.term.lastOutput().After(before) {
			break // it had nothing to clear
		}
	}
	if empty {
		text := command
		if s.term.mode(2004) {
			text = session.PasteStart + command + session.PasteEnd
		}
		if step(text, pasteDelay) {
			unsent = session.Incomplete
			if step("\r", keyDelay) {
				unsent = ""
			}
		}
	}
	bracketed := s.term.mode(2004)
	m.update(s, func() {
		s.unsent, s.submission = unsent, noSubmission
		s.typeHeldLocked(bracketed)
	})
}

// cleared waits until the shell has answered the Ctrl+C that it got after before, and has its prompt again. What is typed
// earlier can be lost in part, or added to what the line had, and then another command runs than the one the user has agreed
// to. A shell that shows nothing had nothing to clear.
func (t *terminal) cleared(before time.Time) bool {
	for end := before.Add(clearTime); ; time.Sleep(shellPoll / 5) {
		last, ready := t.lastOutput(), t.promptBack()
		if ready && last.After(before) && time.Since(last) >= keyDelay {
			return true
		}
		if time.Now().After(end) {
			return ready && !last.After(before)
		}
	}
}
