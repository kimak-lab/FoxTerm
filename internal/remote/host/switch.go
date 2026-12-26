package host

import (
	"errors"
	"net"
	"os"
	"sync"
	"time"

	"foxterm/internal/remote/access"
	"foxterm/internal/remote/api"
	"foxterm/internal/session"
)

// Switch turns remote access on and off. While it is off, there is no socket and no connection, and
// nothing is created on disk. All of its methods are for the app window only.
type Switch struct {
	cfg SwitchConfig

	// setting keeps two changes apart.
	setting sync.Mutex

	mu       sync.Mutex
	store    *access.Store
	server   *Server
	listener net.Listener
	problem  string
}

type SwitchConfig struct {
	// Folder has the keys, the devices, and the log. See access.Open.
	Folder string
	// Socket is where "foxterm connect" looks for the app.
	Socket   string
	Manager  *session.Manager
	App      string
	Defaults func() api.Defaults
	// OnChange is called when State has changed.
	OnChange func()
}

func NewSwitch(cfg SwitchConfig) *Switch { return &Switch{cfg: cfg} }

// Set turns remote access on or off. Turning it off ends all connections.
func (w *Switch) Set(on bool) error {
	w.setting.Lock()
	defer w.setting.Unlock()
	err := w.set(on)
	w.mu.Lock()
	w.problem = ""
	if err != nil {
		w.problem = err.Error()
	}
	w.mu.Unlock()
	return err
}

func (w *Switch) set(on bool) error {
	w.mu.Lock()
	server, listener := w.server, w.listener
	w.mu.Unlock()
	if on == (server != nil) {
		return nil
	}
	if !on {
		w.mu.Lock()
		w.server, w.listener = nil, nil
		w.mu.Unlock()
		_ = listener.Close() // it can only be closed already
		server.Close()
		server.cfg.Access.Log.Add(access.Event{Event: "remote-access", Result: "off"})
		w.cfg.OnChange()
		return nil
	}
	store, err := w.open(true)
	if err != nil {
		return err
	}
	if listener, err = Listen(w.cfg.Socket); err != nil {
		return err
	}
	server = New(Config{Manager: w.cfg.Manager, Access: store, App: w.cfg.App, Defaults: w.cfg.Defaults, OnChange: w.cfg.OnChange})
	store.Log.Add(access.Event{Event: "remote-access", Result: "on"})
	w.mu.Lock()
	w.server, w.listener = server, listener
	w.mu.Unlock()
	go server.Serve(listener)
	w.cfg.OnChange()
	return nil
}

// Close ends all connections, because the app quits. That is not a change of the setting.
func (w *Switch) Close() {
	w.setting.Lock()
	defer w.setting.Unlock()
	if s, err := w.running(); err == nil {
		w.listener.Close()
		s.Close()
	}
}

// open returns the store. Without create, it is nil if remote access was never on.
func (w *Switch) open(create bool) (*access.Store, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.store != nil {
		return w.store, nil
	}
	if _, err := os.Stat(w.cfg.Folder); err != nil && !create {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return nil, err
	}
	store, err := access.Open(w.cfg.Folder)
	w.store = store
	return store, err
}

func (w *Switch) running() (*Server, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.server == nil {
		return nil, errOff
	}
	return w.server, nil
}

var errOff = errors.New("Remote access is off.")

// Changed tells the devices about new projects or terminals. It does nothing on nil, because the
// manager can call it before there is a switch.
func (w *Switch) Changed() {
	if w == nil {
		return
	}
	if s, err := w.running(); err == nil {
		s.Changed()
	}
}

// SwitchState is what the settings page shows.
type SwitchState struct {
	On bool `json:"on"`
	// Problem says why it is not on although the settings say so.
	Problem string       `json:"problem"`
	Devices []DeviceInfo `json:"devices"`
	State
}

// DeviceInfo is a device that the owner has approved.
type DeviceInfo struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Added time.Time `json:"added"`
	// Agents is what agents on the device may use.
	Agents AgentAccess `json:"agents"`
}

// State also has the devices while remote access is off, so that one can be removed before it is
// turned on again.
func (w *Switch) State() (SwitchState, error) {
	out := SwitchState{Devices: []DeviceInfo{}, State: State{Connections: []Connection{}, Ports: []ActivePort{}}}
	store, err := w.open(false)
	if err != nil {
		return out, err
	}
	if store != nil {
		for _, d := range store.Devices() {
			out.Devices = append(out.Devices, DeviceInfo{ID: d.ID, Name: d.Name, Added: d.Added, Agents: agentAccess(w.cfg.Manager, d)})
		}
	}
	w.mu.Lock()
	out.Problem = w.problem
	w.mu.Unlock()
	if s, err := w.running(); err == nil {
		out.On, out.State = true, s.State()
	}
	return out, nil
}

// AddDevice lets one device ask for approval, for a while.
func (w *Switch) AddDevice() error {
	s, err := w.running()
	if err != nil {
		return err
	}
	return s.OpenEnrolment()
}

func (w *Switch) CancelAddDevice() {
	if s, err := w.running(); err == nil {
		s.CloseEnrolment()
	}
}

func (w *Switch) Approve(requestID, name string) error {
	s, err := w.running()
	if err != nil {
		return err
	}
	return s.Approve(requestID, name)
}

func (w *Switch) Refuse(requestID string) error {
	s, err := w.running()
	if err != nil {
		return err
	}
	return s.Refuse(requestID)
}

// anyway returns the server, or one without connections, for what can also be done while remote access
// is off.
func (w *Switch) anyway() (*Server, error) {
	if s, err := w.running(); err == nil {
		return s, nil
	}
	store, err := w.open(false)
	if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, errOff
	}
	return New(Config{Manager: w.cfg.Manager, Access: store, OnChange: w.cfg.OnChange}), nil
}

// RemoveDevice takes all rights from a device and ends its connections.
func (w *Switch) RemoveDevice(id string) error {
	w.setting.Lock()
	defer w.setting.Unlock()
	s, err := w.anyway()
	if err != nil {
		return err
	}
	return s.Remove(id)
}

// SetAgents changes what agents on a device may use. See Server.SetAgents.
func (w *Switch) SetAgents(id string, a access.Agents, closeSessions bool) error {
	w.setting.Lock()
	defer w.setting.Unlock()
	s, err := w.anyway()
	if err != nil {
		return err
	}
	return s.SetAgents(id, a, closeSessions)
}

// TurnOffPort turns off a port that a device uses, see Server.TurnOffPort.
func (w *Switch) TurnOffPort(deviceID, projectID string, port int) error {
	s, err := w.running()
	if err != nil {
		return err
	}
	s.TurnOffPort(deviceID, projectID, port)
	return nil
}

// Answered writes to the log what the user answered an agent. It does nothing on nil, like Changed.
func (w *Switch) Answered(i session.Info, ok bool) {
	if w == nil {
		return
	}
	if s, err := w.running(); err == nil {
		s.Answered(i, ok)
	}
}

// ReplaceKey removes all devices and gives this computer another key.
func (w *Switch) ReplaceKey() error {
	w.setting.Lock()
	defer w.setting.Unlock()
	s, err := w.anyway()
	if err != nil {
		return err
	}
	return s.ReplaceKey()
}

// Log returns the last events, the newest first.
func (w *Switch) Log(limit int) ([]access.Event, error) {
	store, err := w.open(false)
	if err != nil || store == nil {
		return []access.Event{}, err
	}
	return store.Log.Recent(limit)
}
