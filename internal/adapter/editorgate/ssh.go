package editorgate

import (
	"context"
	"io"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/editor"
)

// serveSSH is the ssh server for one connection. It knows what editors need: programs, terminals, files, and
// connections to the loopback of the other computer. Everything else is refused, such as ports that listen there.
func serveSSH(ctx context.Context, c net.Conn, conf *ssh.ServerConfig, link Link) {
	conn, channels, requests, err := ssh.NewServerConn(c, conf)
	if err != nil {
		return
	}
	defer conn.Close()
	go func() {
		for r := range requests {
			// Also for keepalive@openssh.com: any answer is a sign of life.
			if r.WantReply {
				_ = r.Reply(false, nil)
			}
		}
	}()
	for n := range channels {
		switch n.ChannelType() {
		case "session":
			go serveSession(ctx, n, link)
		case "direct-tcpip":
			go serveDial(ctx, n, link)
		default:
			_ = n.Reject(ssh.UnknownChannelType, "FoxTerm does not support this.")
		}
	}
}

func serveDial(ctx context.Context, n ssh.NewChannel, link Link) {
	var to struct {
		Host     string
		Port     uint32
		From     string
		FromPort uint32
	}
	if err := ssh.Unmarshal(n.ExtraData(), &to); err != nil {
		_ = n.Reject(ssh.ConnectionFailed, "This cannot be read.")
		return
	}
	// The host only connects to its loopback anyway, and this says why.
	if ip := net.ParseIP(to.Host); to.Host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		_ = n.Reject(ssh.Prohibited, "FoxTerm only connects to localhost of the other computer.")
		return
	}
	far, err := link.Open(ctx, api.EditorOpenArgs{Use: api.EditorDial, Port: int(to.Port)})
	if err != nil {
		_ = n.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	near, requests, err := n.Accept()
	if err != nil {
		far.Close()
		return
	}
	go ssh.DiscardRequests(requests)
	join(near, far)
}

type halfCloser interface {
	io.ReadWriteCloser
	CloseWrite() error
}

// join copies in both directions, and passes the end of each on. If one of them breaks, both are closed.
func join(a, b halfCloser) {
	defer a.Close()
	defer b.Close()
	done := make(chan struct{})
	pass := func(to, from halfCloser) {
		if _, err := io.Copy(to, from); err != nil {
			a.Close()
			b.Close()
			return
		}
		_ = to.CloseWrite()
	}
	go func() { defer close(done); pass(b, a) }()
	pass(a, b)
	<-done
}

// serveSession runs one program, a shell, or SFTP.
func serveSession(ctx context.Context, n ssh.NewChannel, link Link) {
	ch, requests, err := n.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	var term editor.Terminal
	var far wire.HalfCloser
	var parts *wire.Parts
	defer func() {
		if far != nil {
			far.Close()
		}
	}()
	start := func(a api.EditorOpenArgs) bool {
		if far != nil {
			return false // only one for each session
		}
		var err error
		if far, err = link.Open(ctx, a); err != nil {
			far = nil
			_, _ = io.WriteString(ch.Stderr(), "FoxTerm: "+err.Error()+"\r\n")
			return false
		}
		return true
	}
	for r := range requests {
		ok := false
		var after func()
		switch r.Type {
		case "pty-req":
			var m struct {
				Term                      string
				Cols, Rows, Width, Height uint32
				Modes                     string
			}
			if ssh.Unmarshal(r.Payload, &m) == nil && far == nil {
				term = editor.Terminal{Name: m.Term, Cols: size(m.Cols), Rows: size(m.Rows)}
				if term.Name == "" || strings.ContainsAny(term.Name, "=\x00") {
					term.Name = "xterm-256color"
				}
				ok = true
			}
		case "window-change":
			var m struct{ Cols, Rows, Width, Height uint32 }
			if ssh.Unmarshal(r.Payload, &m) == nil && parts != nil {
				ok = parts.Size(size(m.Cols), size(m.Rows)) == nil
			}
		case "exec", "shell":
			var m struct{ Command string }
			if r.Type == "exec" && (ssh.Unmarshal(r.Payload, &m) != nil || m.Command == "") {
				break
			}
			if start(api.EditorOpenArgs{Use: api.EditorRun, Command: m.Command, Terminal: term}) {
				ok, parts = true, wire.NewParts(far)
				stream, p := far, parts
				after = func() { runProgram(ch, stream, p) }
			}
		case "subsystem":
			var m struct{ Name string }
			if ssh.Unmarshal(r.Payload, &m) == nil && m.Name == "sftp" && start(api.EditorOpenArgs{Use: api.EditorFiles}) {
				ok = true
				stream := far
				after = func() { join(ch, stream) }
			}
		}
		if r.WantReply {
			_ = r.Reply(ok, nil)
		}
		if after != nil {
			go after() // only now, so that nothing comes before the answer
		}
	}
}

func size(n uint32) int { return int(min(n, 1000)) }

// runProgram connects a session to a program, until the program has ended.
func runProgram(ch ssh.Channel, stream io.ReadWriteCloser, parts *wire.Parts) {
	defer ch.Close()
	defer stream.Close()
	go func() {
		if parts.Copy(wire.PartInput, ch) == nil {
			_ = parts.Write(wire.PartInputEnd, nil)
		}
	}()
	for {
		kind, data, err := wire.ReadPart(stream)
		if err != nil {
			return
		}
		switch kind {
		case wire.PartOutput:
			_, err = ch.Write(data)
		case wire.PartError:
			_, err = ch.Stderr().Write(data)
		case wire.PartExit:
			if len(data) == 1 {
				_, err = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(data[0])}))
			}
		}
		if err != nil {
			return
		}
	}
}
