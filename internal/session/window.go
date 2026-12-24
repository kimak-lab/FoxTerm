package session

import (
	"context"
	"sync"
)

// Window has the terminals that the app window shows.
type Window struct {
	manager *Manager
	// output is called in order for each viewer.
	output func(Output)

	mu      sync.Mutex
	viewers map[string]*Viewer
}

// Output is output or a new size for one viewer in the window.
type Output struct {
	ID     string `json:"id"`
	Viewer string `json:"viewer"`
	Seq    uint64 `json:"seq"`
	Data   []byte `json:"data"`
	Size   *Size  `json:"size"`
	// Reset means that the terminal starts over with Size, and that its contents follow. This only
	// happens with terminals of other computers.
	Reset bool `json:"reset"`
}

// Attached is what a new viewer in the window starts with.
type Attached struct {
	Screen
	// Data replaces the text of the screen. That can end in the middle of a character, which would
	// get lost on the way to the window as text.
	Data   []byte `json:"data"`
	Viewer string `json:"viewer"`
	// Seq is the number of the last update already included in the screen.
	Seq uint64 `json:"seq"`
}

func NewWindow(m *Manager, output func(Output)) *Window {
	return &Window{manager: m, output: output, viewers: map[string]*Viewer{}}
}

// Attach returns the contents of a terminal, and passes on its output from then on. Output can
// already arrive before Attach returns.
func (w *Window) Attach(id string) (Attached, error) {
	v, err := w.manager.Watch(id, WatchOptions{History: AllHistory, Buffer: NoLimit, Local: true})
	if err != nil {
		return Attached{}, err
	}
	first, err := v.Next(context.Background())
	if err != nil {
		v.Close()
		return Attached{}, err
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
			w.output(Output{ID: id, Viewer: v.ID(), Seq: u.Seq, Data: u.Output, Size: u.Size})
		}
	}()
	return Attached{Screen: *first.Screen, Data: []byte(first.Screen.Data), Viewer: v.ID(), Seq: first.Seq}, nil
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
