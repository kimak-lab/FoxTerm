package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"foxterm/internal/remote/api"
	"foxterm/internal/remote/wire"
)

const (
	// openTimeout limits one run of ssh until the host has answered.
	openTimeout = 20 * time.Second
	// maxGreeting limits what the user's setup of the shell can print before the answer.
	maxGreeting = 64 << 10
	maxStderr   = 4 << 10
)

// Guide explains how to set up remote access.
const Guide = "https://github.com/kimak-lab/FoxTerm/blob/main/docs/remote-access.md"

// commands start the program on the host. The folder of the first one is often not in the PATH that
// ssh commands get. The last one is for cmd.exe, and is not tested yet.
var commands = []string{
	"foxterm connect",
	"~/.local/bin/foxterm connect",
	`"%LOCALAPPDATA%\Programs\FoxTerm\foxterm.exe" connect`,
}

// Error is a connection that failed.
type Error struct {
	Message string
	// Permanent means that trying again later does not help. The user has to do something first.
	Permanent bool
	// Login means that ssh cannot log in without the user. "ssh address" in a terminal can.
	Login bool
}

func (e *Error) Error() string { return e.Message }

// SSH opens connections with the ssh program of the system, with the user's own settings, keys, and
// known hosts.
type SSH struct {
	// Program is the path of ssh. If it is empty, the one of the system is used.
	Program string
	Env     []string
}

// ownConnection is the key of a context for a connection that must not share the TCP connection of
// ssh with another one, such as a ControlMaster of the user. Those for ports and for the screen are such
// ones, because typing would wait behind what goes through them. The value is the wire.Hello that says
// what the connection is for.
type ownConnection struct{}

// Open starts "foxterm connect" on a host. It returns the command that worked.
func (s SSH) Open(ctx context.Context, address, command string) (net.Conn, string, error) {
	conn, used, err := s.open(ctx, address, command)
	var e *Error
	if ctx.Value(ownConnection{}) != nil && errors.As(err, &e) && e.Login {
		// The user may only be able to log in through a master connection that they have opened.
		return s.open(context.WithValue(ctx, ownConnection{}, nil), address, command)
	}
	return conn, used, err
}

func (s SSH) open(ctx context.Context, address, command string) (net.Conn, string, error) {
	if err := CheckAddress(address); err != nil {
		return nil, "", &Error{Message: err.Error(), Permanent: true}
	}
	try := slices.DeleteFunc(slices.Clone(commands), func(c string) bool { return c == command })
	if command != "" {
		try = slices.Insert(try, 0, command)
	}
	for _, command := range try {
		conn, err := s.run(ctx, address, command)
		if !errors.Is(err, errNotFound) {
			return conn, command, err
		}
	}
	return nil, "", &Error{Permanent: true, Message: "FoxTerm was not found on the other computer. Install it there, or enter the command that starts it, followed by connect."}
}

var errNotFound = errors.New("the command was not found")

var errNoAnswer = &Error{Message: "The other computer did not answer in time."}

// args never has an option that weakens the check of the host key. The user's settings decide on it.
func args(address, command string) []string {
	return []string{
		"-T",
		"-o", "BatchMode=yes", // there is nobody to answer a question
		"-o", "ClearAllForwardings=yes",
		"-a", "-x", // nor the keys and the screen of this computer, for as long as the app runs
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=5",
		"-o", "ServerAliveCountMax=3",
		"--", address, command,
	}
}

func (s SSH) run(ctx context.Context, address, command string) (net.Conn, error) {
	program := s.Program
	if program == "" {
		var err error
		if program, err = systemSSH(); err != nil {
			return nil, &Error{Permanent: true, Message: "The ssh program was not found on this computer. Install the OpenSSH client."}
		}
	}
	options := args(address, command)
	if ctx.Value(ownConnection{}) != nil {
		options = slices.Insert(options, 1, "-o", "ControlPath=none")
	}
	cmd := exec.Command(program, options...)
	cmd.Env = s.Env
	// Something that ssh leaves running in the background can keep its output open.
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	var stderr tail
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Unlike StdoutPipe, this stays open until everything was read, also after ssh has ended.
	out, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = w
	err = cmd.Start()
	w.Close()
	if err != nil {
		out.Close()
		return nil, &Error{Permanent: true, Message: "Cannot start ssh: " + err.Error()}
	}
	p := &process{cmd: cmd, exited: make(chan struct{})}

	type result struct {
		status api.Status
		err    error
	}
	answered := make(chan result, 1)
	go func() {
		status, err := readStatus(out)
		answered <- result{status, err}
	}()
	timeout := time.NewTimer(openTimeout)
	defer timeout.Stop()
	select {
	case r := <-answered:
		if r.err == nil && r.status == api.OK {
			go p.wait()
			return &sshConn{Conn: wire.Stdio(out, in), process: p}, nil
		}
		in.Close()
		out.Close()
		if r.err == nil {
			p.stop()
			return nil, statusError(r.status)
		}
		// Without an answer, ssh is about to say why.
		go p.wait()
		select {
		case <-p.exited:
		case <-time.After(5 * time.Second):
			p.stop()
		}
		return nil, sshError(cmd.ProcessState.ExitCode(), stderr.String())
	case <-timeout.C:
		p.stop()
		out.Close()
		return nil, errNoAnswer
	case <-ctx.Done():
		p.stop()
		out.Close()
		return nil, ctx.Err()
	}
}

// readStatus skips everything until the line of "foxterm connect". It reads nothing after that line.
func readStatus(r io.Reader) (api.Status, error) {
	var seen []byte
	for b := make([]byte, 1); len(seen) < maxGreeting; {
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		seen = append(seen, b[0])
		if b[0] != '\n' {
			continue
		}
		line := seen[bytes.LastIndexByte(seen[:len(seen)-1], '\n')+1:]
		// A greeting may end without a line break.
		if i := bytes.Index(line, []byte(api.Marker)); i >= 0 {
			return api.Status(bytes.TrimSpace(line[i+len(api.Marker):])), nil
		}
	}
	return "", errors.New("the other computer says too much")
}

func statusError(s api.Status) error {
	switch s {
	case api.NotRunning:
		return &Error{Message: "FoxTerm is not running on the other computer. Open it there."}
	case api.Off:
		return &Error{Message: "Remote access is off on the other computer. Turn it on there, in Settings > Remote access."}
	case api.InSession:
		return &Error{Permanent: true, Message: "The other computer refused this, because it comes from a session of an AI CLI."}
	case api.Address:
		return &Error{Permanent: true, Message: "The other computer only accepts connections from its local network or a VPN. " +
			"Over the internet, both computers must be in the same VPN, and the address must be the one in the VPN. See " + Guide}
	}
	return &Error{Permanent: true, Message: "The other computer has a version of FoxTerm that this one does not understand. Update both."}
}

// sshError explains why ssh ended without a connection.
func sshError(code int, stderr string) error {
	const failed = 255 // of ssh itself, and not of the command
	if code != failed {
		if strings.Contains(stderr, "usage: foxterm") {
			return &Error{Permanent: true, Message: "FoxTerm on the other computer is too old for remote access. Update it there."}
		}
		return errNotFound
	}
	e := &Error{Message: "Cannot connect with ssh."}
	if stderr != "" {
		e.Message = stderr
	}
	for _, s := range []string{"Permission denied", "Host key verification failed", "REMOTE HOST IDENTIFICATION HAS CHANGED", "Too many authentication failures"} {
		// Trying again and again would also look like an attack to the host.
		if strings.Contains(stderr, s) {
			e.Permanent, e.Login = true, true
		}
	}
	if strings.Contains(stderr, "Bad configuration option") {
		e.Permanent = true
	}
	return e
}

// tail keeps the end of what ssh prints, without anything that is not text.
type tail struct {
	mu   sync.Mutex
	last []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = append(t.last, p...)
	t.last = slices.Clone(t.last[max(0, len(t.last)-maxStderr):])
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(string(t.last), "")))
}

// process is a running ssh.
type process struct {
	cmd    *exec.Cmd
	exited chan struct{}
	once   sync.Once
}

func (p *process) wait() {
	p.once.Do(func() {
		_ = p.cmd.Wait()
		close(p.exited)
	})
	<-p.exited
}

func (p *process) stop() {
	_ = p.cmd.Process.Kill()
	p.wait()
}

// sshConn ends ssh together with the connection.
type sshConn struct {
	net.Conn
	process *process
}

func (c *sshConn) Close() error {
	err := c.Conn.Close()
	// ssh ends by itself once its input is closed, unless the network is gone.
	go func() {
		select {
		case <-c.process.exited:
		case <-time.After(time.Second):
			c.process.stop()
		}
	}()
	return err
}
