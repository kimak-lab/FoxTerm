// Package editorgate is what the gate for editors needs of the system: the socket that ssh connects to, which programs
// are at the other end of it, and the settings of ssh. Package editorgate of the adapters decides who may pass.
package editorgate

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"foxterm/internal/domain/editor"
	"foxterm/internal/infra/procenv"
)

// ProxyCommand is the argument with which ssh runs FoxTerm.
const ProxyCommand = "editor-proxy"

// Listen opens the socket. Only the user can connect to it.
func Listen(path string) (net.Listener, error) {
	// What an earlier run has left. The app only runs once.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// RunProxy connects ssh to the app. computer is the one that ssh was asked for.
func RunProxy(path, computer string, in io.Reader, out io.Writer) error {
	c, err := net.Dial("unix", path)
	if err != nil {
		return errors.New("FoxTerm does not let an editor in now. Open the project from FoxTerm.")
	}
	defer c.Close()
	if _, err := io.WriteString(c, computer+"\n"); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(c, in)
		_ = c.(*net.UnixConn).CloseWrite()
	}()
	if n, err := io.Copy(out, c); n == 0 {
		// The app says why in its own window and log, and not to a program that it does not trust.
		return errors.New("FoxTerm has refused this connection. Open the project from FoxTerm.")
	} else if err != nil {
		return err
	}
	return nil
}

// Chain returns the program at the other end of a connection, then its parent, and so on. isAgent reports whether a
// program is a session of an AI CLI.
func Chain(conn net.Conn, isAgent func(pid int) bool) ([]editor.Program, error) {
	c, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, errors.New("not a connection of the socket")
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	var pid int
	var failed error
	if err := raw.Control(func(fd uintptr) { pid, failed = peer(fd) }); err != nil || failed != nil {
		return nil, errors.Join(err, failed)
	}
	var chain []editor.Program
	seen := map[int]bool{}
	for pid > 1 && !seen[pid] {
		seen[pid] = true
		p, err := look(pid)
		if err != nil {
			return nil, fmt.Errorf("cannot look at the program %d: %w", pid, err)
		}
		p.PID, p.Path = pid, filepath.ToSlash(p.Path)
		p.Agent = isAgent(pid) || procenv.Marked(pid)
		next := procenv.Parent(pid)
		if len(chain) > 0 && !p.Started.IsZero() && p.Started.After(chain[len(chain)-1].Started) {
			// Its ID was used again: the real parent is gone. Windows does that.
			break
		}
		chain = append(chain, p)
		pid = next
	}
	return chain, nil
}

// Roots returns where the programs of the editors are, for editor.FindOrigin.
func Roots(found []editor.Editor) map[editor.ID][]string {
	out := map[editor.ID][]string{}
	for _, e := range found {
		if e.Path == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(e.Path)
		if err != nil {
			continue
		}
		roots := []string{editor.Root(filepath.ToSlash(real))}
		if folder, name := filepath.Split(e.Path); folder == "/snap/bin/" {
			roots = []string{"/snap/" + name} // the program itself is the one of snap
		}
		if e.ID == editor.Zed && strings.HasPrefix(real, "/usr/bin/") {
			roots = append(roots, "/usr/lib/zed", "/usr/libexec/zed-editor") // where packages have the editor behind the command
		}
		out[e.ID] = slices.Compact(roots)
	}
	return out
}
