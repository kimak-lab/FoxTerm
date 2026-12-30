package client

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/editor"
)

var errNoEditors = errors.New("The other computer cannot let editors in. Update FoxTerm there.")

// EditorLink is a connection to the host for one connection of an editor. It only lives as long as that, and is not
// made again. Only package editorgate may use it, after the user has opened the editor: agents never get a way to it.
type EditorLink struct {
	l    *link
	read chan struct{}

	mu      sync.Mutex
	stopped bool
}

// CheckEditors asks the host whether editors here may open its projects. The error says what to do if not.
func (c *Client) CheckEditors(ctx context.Context) error {
	c.mu.Lock()
	l := c.link
	c.mu.Unlock()
	if l == nil {
		return errOffline
	}
	if !slices.Contains(l.features, api.FeatureEditors) {
		return errNoEditors
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return l.call(ctx, api.EditorCheck, struct{}{}, nil)
}

// OpenEditor connects for an editor. again tells that the editor connects by itself.
func (c *Client) OpenEditor(ctx context.Context, id editor.ID, again bool) (*EditorLink, error) {
	cfg := c.cfg
	c.mu.Lock()
	cfg.Host = c.host // with where it is now
	c.mu.Unlock()
	conn, hello, err := dial(withHello(ctx, api.EditorHello(cfg.App)), cfg, wire.Pin(cfg.Host.Key))
	if err != nil {
		return nil, err
	}
	if !slices.Contains(hello.Features, api.FeatureEditors) {
		conn.NetConn().Close()
		return nil, errNoEditors
	}
	l := newLink(conn, nil, func(uint32, []byte) {})
	l.features = hello.Features
	e := &EditorLink{l: l, read: make(chan struct{})}
	l.event = e.event
	l.mux = l.newMux(api.EditorWindow, api.EditorClose)
	go func() { l.run(); close(e.read) }()
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err = l.ping(ctx)
	if err == nil {
		err = l.call(ctx, api.EditorOn, api.EditorOnArgs{Editor: id, Again: again}, nil)
	}
	if err != nil {
		e.Close()
		return nil, err
	}
	go l.keepAlive()
	return e, nil
}

// event takes what the host says about streams, and that its user has ended this.
func (e *EditorLink) event(name string, data []byte) {
	var err error
	switch name {
	case api.EditorWindow:
		var a api.PortWindowArgs
		if err = json.Unmarshal(data, &a); err == nil {
			err = e.l.mux.Credit(a.Stream, a.Bytes)
		}
	case api.EditorClose:
		var a api.PortStreamArgs
		if err = json.Unmarshal(data, &a); err == nil {
			err = e.l.mux.Drop(a.Stream)
		}
	case api.EditorStopped:
		e.mu.Lock()
		e.stopped = true
		e.mu.Unlock()
		err = errLost
	}
	if err != nil {
		e.l.close(errLost)
	}
}

// Open starts a program, connects to a port, or uses files on the host, see api.EditorUse. The end of what it returns
// must be closed.
func (e *EditorLink) Open(ctx context.Context, a api.EditorOpenArgs) (wire.HalfCloser, error) {
	var answer *pending
	id, err := e.l.mux.Open(func(id uint32) (err error) {
		a.Stream = id
		if answer, err = e.l.send(api.EditorOpen, a); err != nil {
			e.l.close(errLost)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := e.l.await(ctx, answer, nil, nil); err != nil {
		var refused *api.Error
		if errors.As(err, &refused) {
			_ = e.l.mux.Drop(id)
		} else {
			e.l.mux.Reset(id)
		}
		return nil, err
	}
	near, far := wire.Duplex()
	e.l.mux.Start(id, far)
	return near, nil
}

// Done is closed when the connection has ended.
func (e *EditorLink) Done() <-chan struct{} { return e.l.done }

// Stopped reports whether the user of the host has ended it. Then the editor may not connect by itself.
func (e *EditorLink) Stopped() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopped
}

func (e *EditorLink) Close() {
	e.l.close(errLost)
	<-e.read
	e.l.mux.Wait()
}

// IsEditorStopped reports whether an error of OpenEditor is that the user of the host has stopped the editors.
func IsEditorStopped(err error) bool {
	var refused *api.Error
	return errors.As(err, &refused) && refused.Code == api.EditorTurnedOff
}
