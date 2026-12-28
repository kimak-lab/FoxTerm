package host

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
)

// maxEditors is how many connections of editors a device can have. An editor uses one or two for a window.
const maxEditors = 16

var (
	errEditorNotOn     = &api.Error{Code: api.Failed, Message: "This connection is not for an editor."}
	errEditorTurnedOff = &api.Error{Code: api.EditorTurnedOff, Message: "The editors were stopped on the other computer. Open the project from FoxTerm again."}
)

// ActiveEditor is a connection of an editor on a device.
type ActiveEditor struct {
	DeviceID string    `json:"deviceId"`
	Editor   string    `json:"editor"` // its name
	Since    time.Time `json:"since"`
}

// forEditor reports whether an operation is only for a connection of an editor.
func forEditor(op string) bool {
	switch op {
	case api.EditorOn, api.EditorOpen, api.EditorWindow, api.EditorClose:
		return true
	}
	return false
}

// editorOn makes this the connection of an editor.
func (c *conn) editorOn(a api.EditorOnArgs) (any, error) {
	if c.mux != nil || c.server.cfg.Editors == nil {
		return nil, errEditorNotOn
	}
	if !a.Editor.Known() {
		return nil, errors.New("FoxTerm does not know this editor.")
	}
	if !c.server.spendBudget(api.EditorOn, c.device) {
		return nil, errors.New("Editors connect too often.")
	}
	e := c.event("editor", "ok")
	e.Editor = a.Editor.Name()
	s := c.server
	s.mu.Lock()
	n := 0
	for _, o := range s.conns {
		if o.device == c.device && o.editorOnly {
			n++
		}
	}
	stopped := s.editorsStopped[c.device]
	if stopped && !a.Again {
		delete(s.editorsStopped, c.device)
		stopped = false
	}
	s.mu.Unlock()
	switch {
	case stopped:
		return nil, errEditorTurnedOff
	case n > maxEditors:
		return nil, errors.New("Too many editors are connected.")
	}
	mux := c.newMux(api.EditorWindow, api.EditorClose)
	c.mu.Lock()
	c.mux, c.editor = mux, a.Editor
	c.mu.Unlock()
	s.cfg.Access.Log.Add(e)
	s.cfg.OnChange()
	return struct{}{}, nil
}

// editorOpen takes the number of a new stream, and starts what it is for in the background.
func (c *conn) editorOpen(req api.Request) (any, error) {
	var a api.EditorOpenArgs
	if err := wire.Decode(req.Args, &a); err != nil {
		return nil, err
	}
	mux := c.mux
	if mux == nil {
		return nil, errEditorNotOn
	}
	// First, as in portOpen.
	switch err := mux.Accept(a.Stream); {
	case errors.Is(err, wire.ErrTooManyStreams):
		return nil, errPortsBusy
	case err != nil:
		c.close() // the client does not follow the protocol
		return nil, err
	}
	c.server.work.Go(func() {
		conn, err := c.editorStream(a)
		if err != nil {
			_ = mux.Drop(a.Stream) // the number was accepted, so this cannot fail
			c.answer(req.ID, nil, err)
			return
		}
		c.answer(req.ID, struct{}{}, nil)
		<-mux.Start(a.Stream, conn)
	})
	return nil, errAnswerLater
}

// editorStream returns what the client talks to on a stream.
func (c *conn) editorStream(a api.EditorOpenArgs) (wire.HalfCloser, error) {
	switch a.Use {
	case api.EditorDial:
		select {
		case c.dialing <- struct{}{}:
			defer func() { <-c.dialing }()
		default:
			return nil, errPortsBusy
		}
		if a.Port < 1 || a.Port > 65535 {
			return nil, errors.New("There is no such port.")
		}
		ctx, cancel := context.WithCancel(c.ctx)
		defer cancel()
		tcp, err := dialLoopback(ctx, a.Port)
		if err != nil {
			return nil, err
		}
		return tcp, nil
	case api.EditorRun:
		p, err := c.server.cfg.Editors.Run(a.Command, a.Terminal)
		if err != nil {
			return nil, err
		}
		far, near := wire.Duplex()
		c.server.work.Go(func() { serveProgram(near, p) })
		return far, nil
	case api.EditorFiles:
		far, near := wire.Duplex()
		c.server.work.Go(func() {
			// The error is about this connection only, and the editor sees that it has ended.
			_ = c.server.cfg.Editors.Files(near)
			_ = near.CloseWrite()
			near.Close()
		})
		return far, nil
	}
	return nil, errors.New("FoxTerm does not know what this is for.")
}

// serveProgram connects a program to its stream, until both have ended. If the stream ends first, the program loses
// its input, output, and terminal.
func serveProgram(stream net.Conn, p editor.Process) {
	defer p.Close()
	defer stream.Close()
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		for {
			kind, data, err := wire.ReadPart(stream)
			if err != nil {
				p.Close() // the editor is gone. Closing it more than once does nothing.
				return
			}
			switch kind {
			case wire.PartInput:
				_, _ = p.Stdin().Write(data) // a program does not have to read it
			case wire.PartInputEnd:
				_ = p.Stdin().Close()
			case wire.PartSize:
				if cols, rows, ok := wire.ParseSize(data); ok {
					_ = p.Resize(cols, rows)
				}
			}
		}
	}()
	parts := wire.NewParts(stream)
	output := make(chan struct{}, 2)
	from := func(kind wire.PartKind, r io.Reader) {
		if r != nil {
			_ = parts.Copy(kind, r)
		}
		output <- struct{}{}
	}
	go from(wire.PartOutput, p.Stdout())
	go from(wire.PartError, p.Stderr())
	ended := make(chan int, 1)
	go func() { ended <- p.Wait() }()
	var code int
	select {
	case code = <-ended:
	case <-gone:
		return // the program may go on without the editor, as with ssh
	}
	left := 2
	if p.Stderr() == nil {
		// The terminal has nothing more once the program has ended, and what it had last comes before the end.
		<-output
		<-output
		left = 0
	}
	_ = parts.Write(wire.PartExit, []byte{byte(code)})
	// Programs in the background can still write, as with ssh.
	for range left {
		select {
		case <-output:
		case <-gone:
			return
		}
	}
	if h, ok := stream.(wire.HalfCloser); ok {
		_ = h.CloseWrite()
	}
	<-gone
}

// StopEditors ends the connections of all editors on a device. They cannot connect again until the user of the device
// opens a project from FoxTerm. Only the app window may call this.
func (s *Server) StopEditors(deviceID string) {
	s.mu.Lock()
	s.editorsStopped[deviceID] = true
	conns := slices.Clone(s.conns)
	s.mu.Unlock()
	for _, c := range conns {
		if c.device != deviceID || !c.editorOnly {
			continue
		}
		c.mu.Lock()
		on, id := c.mux != nil, c.editor
		c.mu.Unlock()
		if on {
			e := c.event("editor", "ok: stopped here")
			e.Editor = id.Name()
			s.cfg.Access.Log.Add(e)
		}
		// The message is only a courtesy, so it does not hold this up.
		go func() {
			told := make(chan struct{})
			go func() { c.message(api.EditorStopped, struct{}{}); close(told) }()
			select {
			case <-told:
				time.Sleep(editorGrace)
			case <-time.After(editorGrace):
			}
			c.close()
		}()
	}
}

// editorGrace is how long a connection stays open for the message that it ends.
const editorGrace = 200 * time.Millisecond

func (c *conn) activeEditor() (ActiveEditor, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ActiveEditor{DeviceID: c.device, Editor: c.editor.Name(), Since: c.since}, c.editorOnly && c.mux != nil
}

func sortEditors(list []ActiveEditor) {
	slices.SortFunc(list, func(a, b ActiveEditor) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.DeviceID, b.DeviceID))
	})
}

// SetEditors lets the editors on a device open projects of this computer, or not.
func (w *Switch) SetEditors(id string, on bool) error {
	w.setting.Lock()
	defer w.setting.Unlock()
	s, err := w.anyway()
	if err != nil {
		return err
	}
	return s.SetEditors(id, on)
}

// SetEditors is the one of Switch.
func (s *Server) SetEditors(id string, on bool) error {
	if err := s.cfg.Access.SetEditors(id, on); err != nil {
		return err
	}
	result := "on"
	if !on {
		result = "off"
		s.StopEditors(id)
	}
	d, _ := s.cfg.Access.Device(id)
	s.cfg.Access.Log.Add(access.Event{Event: "editors", Result: result, DeviceID: id, Device: d.Name})
	s.cfg.OnChange()
	return nil
}

// StopEditors is the one of Server.
func (w *Switch) StopEditors(deviceID string) error {
	s, err := w.running()
	if err != nil {
		return err
	}
	s.StopEditors(deviceID)
	return nil
}
