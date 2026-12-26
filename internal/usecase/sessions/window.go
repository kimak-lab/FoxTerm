package sessions

import (
	"context"
	"sync"

	"foxterm/internal/domain/session"
)

// Window has the terminals that the app window shows.
type Window struct {
	manager *Manager
	// output is called in order for each viewer.
	output func(session.Output)

	mu      sync.Mutex
	viewers map[string]*Viewer
}

func NewWindow(m *Manager, output func(session.Output)) *Window {
	return &Window{manager: m, output: output, viewers: map[string]*Viewer{}}
}

// Attach returns the contents of a terminal, and passes on its output from then on. Output can
// already arrive before Attach returns.
func (w *Window) Attach(id string) (session.Attached, error) {
	v, err := w.manager.Watch(id, WatchOptions{History: session.AllHistory, Buffer: NoLimit, Local: true})
	if err != nil {
		return session.Attached{}, err
	}
	first, err := v.Next(context.Background())
	if err != nil {
		v.Close()
		return session.Attached{}, err
	}
	w.mu.Lock()
	w.viewers[v.ID()] = v
	w.mu.Unlock()
	go func() {
		defer w.Detach(v.ID())
		for {
			u, err := v.Next(context.Background())
			if err != nil {
				return
			}
			w.output(session.Output{ID: id, Viewer: v.ID(), Seq: u.Seq, Data: u.Output, Size: u.Size})
		}
	}()
	return session.Attached{Screen: *first.Screen, Data: []byte(first.Screen.Data), Viewer: v.ID(), Seq: first.Seq}, nil
}

// Detach stops the output of one viewer. It takes the ID of the viewer and not of the terminal,
// because calls from the window can arrive out of order: the terminal may be shown again already.
func (w *Window) Detach(viewer string) {
	w.mu.Lock()
	v := w.viewers[viewer]
	delete(w.viewers, viewer)
	w.mu.Unlock()
	if v != nil {
		v.Close()
	}
}
