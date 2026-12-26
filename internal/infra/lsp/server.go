package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/infra/pty"
)

const (
	initWait = 60 * time.Second
	// stopWait is how long a server gets to end by itself. One that is still loading a project does
	// not answer, so it is killed, with everything that it runs.
	stopWait = 500 * time.Millisecond
)

type key struct{ project, language string }

// server is the process of one language server for one project.
type server struct {
	key     key
	program lsp.Program
	// folder is that of the project, as the user has allowed it, and dir the same without links,
	// which is the root that the server is told.
	folder, dir string

	// ready is closed once the server is initialized, or has failed to, which startErr then says.
	ready    chan struct{}
	startErr error
	// done is closed once stop has ended everything.
	done chan struct{}

	mu          sync.Mutex
	stopped     bool
	initialized bool
	conn        *conn
	// kill ends the process group or job of the server, only once.
	kill   func()
	pid    int
	exited chan struct{}

	// The Manager protects these with its lock.
	users   int
	used    time.Time
	running bool

	// docMu protects what follows, and keeps the order of the messages about it. The server has at
	// most one document open: the one of the last question. So what it knows of every other file is
	// what is on disk.
	docMu   sync.Mutex
	doc     string // its URI
	text    string
	version int
	tracker tracker
}

func newServer(k key, program lsp.Program, folder, dir string) *server {
	return &server{
		key: k, program: program, folder: folder, dir: dir,
		ready: make(chan struct{}), done: make(chan struct{}), exited: make(chan struct{}),
	}
}

func (s *server) isStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

// start runs the server and initializes it. asked and failed are as for newConn.
func (s *server) start(env []string, asked func(string), failed func(error)) error {
	// What changes from now on is told to the server.
	s.docMu.Lock()
	s.tracker.scan(context.Background(), s.dir, s.key.language)
	s.docMu.Unlock()

	c, err := s.run(env, asked, failed)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), initWait)
	defer cancel()
	var result struct {
		Capabilities struct {
			DiagnosticProvider json.RawMessage `json:"diagnosticProvider"`
		} `json:"capabilities"`
	}
	err = c.call(ctx, "initialize", map[string]any{
		// A server ends when this process is gone.
		"processId":             os.Getpid(),
		"clientInfo":            map[string]any{"name": "FoxTerm"},
		"rootUri":               fileURI(s.dir),
		"workspaceFolders":      []any{map[string]any{"uri": fileURI(s.dir), "name": filepath.Base(s.dir)}},
		"initializationOptions": initOptions(s.key.language),
		"capabilities":          capabilities(s.key.language),
	}, &result)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("The language server did not start in time.")
	case err != nil:
		return err
	case result.Capabilities.DiagnosticProvider == nil:
		return fmt.Errorf("%s is too old: it cannot be asked for errors. Update it.", s.program.Path)
	}
	if err := c.notify("initialized", struct{}{}); err != nil {
		return err
	}
	s.mu.Lock()
	s.initialized = true
	s.mu.Unlock()
	return nil
}

func (s *server) run(env []string, asked func(string), failed func(error)) (*conn, error) {
	cmd := command(s.program, s.dir, env)
	input, toServer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fromServer, output, err := os.Pipe()
	if err != nil {
		_, _ = input.Close(), toServer.Close()
		return nil, err
	}
	// The ends of the server are only its own once it has them.
	defer input.Close()
	defer output.Close()
	cmd.Stdin, cmd.Stdout = input, output

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		_, _ = toServer.Close(), fromServer.Close()
		return nil, errStopped
	}
	kill, err := pty.StartTree(cmd)
	if err != nil {
		_, _ = toServer.Close(), fromServer.Close()
		return nil, fmt.Errorf("Cannot start %s: %w", s.program.Path, err)
	}
	// Only once, because the number of an ended group can be that of another one later.
	s.kill, s.pid = sync.OnceFunc(kill), cmd.Process.Pid
	s.conn = newConn(fromServer, toServer, asked, failed)
	c, stop := s.conn, s.kill
	go func() {
		_ = cmd.Wait()
		// What the server has started goes with it.
		stop()
		close(s.exited)
		// Its output ends now, unless something has left the group with it.
		time.AfterFunc(stopWait, func() { c.fail(errStopped) })
	}()
	return c, nil
}

// stop ends the server and everything that it runs, and returns once that is done.
func (s *server) stop() {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		<-s.done
		return
	}
	s.stopped = true
	c, kill, initialized := s.conn, s.kill, s.initialized
	s.mu.Unlock()
	defer close(s.done)
	if kill == nil {
		return
	}
	if initialized && c.error() == nil {
		ctx, cancel := context.WithTimeout(context.Background(), stopWait)
		defer cancel()
		if c.call(ctx, "shutdown", nil, nil) == nil {
			_ = c.notify("exit", nil)
			c.closeInput()
			select {
			case <-s.exited:
			case <-ctx.Done():
			}
		}
	}
	kill()
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
	}
	c.fail(errStopped)
}

// ask opens the document with its text, after telling the server what else has changed, and sends a
// request about it. The result is how to wait for the answer.
func (s *server) ask(ctx context.Context, uri, languageID, text, method string, params map[string]any) (func(context.Context, any) error, error) {
	s.docMu.Lock()
	defer s.docMu.Unlock()
	s.mu.Lock()
	c := s.conn
	s.mu.Unlock()

	for changes := s.tracker.scan(ctx, s.dir, s.key.language); len(changes) > 0; {
		n := min(len(changes), maxChanges)
		if err := c.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": changes[:n]}); err != nil {
			return nil, err
		}
		changes = changes[n:]
	}

	var err error
	switch {
	case s.doc != uri:
		if s.doc != "" {
			if err := c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": s.doc}}); err != nil {
				return nil, err
			}
		}
		s.version = 1
		err = c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
			"uri": uri, "languageId": languageID, "version": s.version, "text": text,
		}})
	case s.text != text:
		s.version++
		err = c.notify("textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": uri, "version": s.version},
			"contentChanges": []any{map[string]any{"text": text}},
		})
	}
	if err != nil {
		return nil, err
	}
	s.doc, s.text = uri, text
	params["textDocument"] = map[string]any{"uri": uri}
	return c.request(method, params)
}
