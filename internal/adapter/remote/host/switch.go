package host

import (
	"context"
	"errors"
	"log"
	"net"
	"net/netip"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/store"
	"foxterm/internal/usecase/comments"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/sessions"
)

// Switch turns remote access on and off. While it is off, there is no open port and no connection, and
// nothing is created on disk. All of its methods are for the app window only.
type Switch struct {
	cfg SwitchConfig

	// setting keeps two changes apart.
	setting  sync.Mutex
	drafts   *drafts
	comments *commentKeeper

	mu       sync.Mutex
	store    *devices.Store
	server   *Server
	listener net.Listener
	port     int // that listener has
	problem  string
	window   Window // for the server, also the next one
}

type SwitchConfig struct {
	// Vault has the keys, the devices, and the log. See devices.Open.
	Vault access.Vault
	// Listen opens the port for other computers. admit is asked about the addresses of each connection.
	Listen   func(port int, admit func(from, to netip.Addr) error) (net.Listener, error)
	Manager  *sessions.Manager
	App      string
	Defaults func() api.Defaults
	// OnChange is called when State has changed.
	OnChange func()
	// OnPresence is called when People may have changed.
	OnPresence func()
	// OnControl is called when Controls may have changed.
	OnControl func()
	// Identify is for the server, see Config.Identify.
	Identify func(access.Device) session.Person
	// OnDraft is told, in order, what the app window has not seen of the shared drafts that it has open.
	OnDraft func(api.DraftState)
	// OnNews is for the server, see Config.OnNews.
	OnNews func(api.News)
	// Comments is the file that keeps the comments, see comments.Open, and OnComments is called when the app
	// window may have to read them again.
	Comments   store.File
	OnComments func()
	// Screen shares the screen of this computer, see Config.Screen.
	Screen screen.System
	// ClipFiles is the one of Config.
	ClipFiles screen.ClipFileSystem
	// Editors, Files, and Addrs are for the server, see Config.
	Editors editor.Host
	Files   files.Reader
	Addrs   func() ([]netip.Addr, error)
	// Sharing lets members of organizations in. Listen must return a Listener with their connections then.
	Sharing *Sharing
}

func NewSwitch(cfg SwitchConfig) *Switch {
	if cfg.OnPresence == nil {
		cfg.OnPresence = func() {}
	}
	if cfg.OnControl == nil {
		cfg.OnControl = func() {}
	}
	if cfg.OnComments == nil {
		cfg.OnComments = func() {}
	}
	w := &Switch{cfg: cfg}
	w.comments = newComments(cfg.Manager, comments.Open(cfg.Comments), w.logIfAny)
	// Also while remote access is off, the window has its drafts, and they stay.
	w.drafts = newDrafts(cfg.Manager, w.logIfAny, cfg.OnDraft)
	return w
}

// logIfAny writes to the log, if remote access was ever on.
func (w *Switch) logIfAny(e access.Event) {
	if store, err := w.open(false); err == nil && store != nil {
		store.Log.Add(e)
	}
	if e.Guest != nil && w.cfg.Sharing != nil && w.cfg.Sharing.OnEvent != nil {
		e.Time = time.Now()
		w.cfg.Sharing.OnEvent(e)
	}
}

// OpenDraft opens the shared draft of a terminal of this computer for the app window, which is then told
// about changes with SwitchConfig.OnDraft. It works also while remote access is off.
func (w *Switch) OpenDraft(a api.DraftOpenArgs) (api.DraftState, error) {
	return w.drafts.openWindow(a)
}

// PushDraft takes changes of the app window.
func (w *Switch) PushDraft(a api.DraftPushArgs) error { return w.drafts.pushWindow(a) }

// SendDraft types a draft into its terminal for the app window, and presses Enter.
func (w *Switch) SendDraft(a api.DraftSendArgs) error { return w.drafts.sendWindow(a) }

// AskDraft asks those who may send a draft to do so, for the app window.
func (w *Switch) AskDraft(a api.DraftAskArgs) error {
	person := api.Person{ID: api.OwnerID}
	project, added, err := w.drafts.ask(w.drafts.window, person, access.Event{Result: "ok", Person: string(access.Owner)}, a, everyProject)
	if added {
		w.mu.Lock()
		server := w.server
		w.mu.Unlock()
		if server != nil {
			server.sendAsked(a.Terminal, project, person, api.HostWindow)
		}
	}
	return draftError(err)
}

// CloseDraft removes the cursor of the app window, which is not told about the draft anymore.
func (w *Switch) CloseDraft(terminal string) { w.drafts.leave(w.drafts.window, terminal) }

// The comments of this computer, for the app window. They work also while remote access is off.

// CommentCounts returns the terminals that have comments.
func (w *Switch) CommentCounts() []api.CommentCount { return w.comments.counts(everyProject).Terminals }

// Comments returns the comments of a terminal.
func (w *Switch) Comments(terminal string) (api.CommentThreads, error) {
	return w.comments.list(terminal, w.comments.window())
}

// AddComment starts a thread, or replies to one.
func (w *Switch) AddComment(a api.CommentAddArgs) error {
	return w.commented(w.comments.add(a, w.comments.window()))
}

// ResolveComment marks a thread as done, or takes that back.
func (w *Switch) ResolveComment(a api.CommentResolveArgs) error {
	return w.commented(w.comments.resolve(a, w.comments.window()))
}

// DeleteComment removes a comment of anyone.
func (w *Switch) DeleteComment(a api.CommentDeleteArgs) error {
	return w.commented(w.comments.delete(a, w.comments.window()))
}

// commented tells everyone after a change of the app window here, or of the manager.
func (w *Switch) commented(err error) error {
	if err == nil {
		if s, off := w.running(); off == nil {
			s.commentsChanged()
		}
		w.cfg.OnComments()
	}
	return err
}

// TerminalRenamed keeps the comments of a terminal that has another name. It does nothing on nil, like
// Changed.
func (w *Switch) TerminalRenamed(projectID, from, to string) {
	if w == nil {
		return
	}
	if err := w.commented(w.comments.store.Rename(projectID, from, to)); err != nil {
		log.Printf("the comments of %s did not follow its new name: %v", from, err)
	}
}

// ProjectRemoved deletes the comments of a project that is removed. It does nothing on nil, like Changed.
func (w *Switch) ProjectRemoved(projectID, name string) {
	if w == nil {
		return
	}
	terminals, err := w.comments.store.RemoveProject(projectID)
	if err != nil {
		log.Printf("cannot delete the comments of project %s: %v", name, err)
		return
	}
	for _, terminal := range terminals {
		w.logIfAny(access.Event{Event: "comment-delete", Result: "ok: project removed", Project: name, Terminal: terminal})
	}
	_ = w.commented(nil)
}

// Set turns remote access on, on a port, or off. Turning it off or changing the port ends all connections.
func (w *Switch) Set(on bool, port int) error {
	w.setting.Lock()
	defer w.setting.Unlock()
	err := w.set(on, port)
	w.mu.Lock()
	w.problem = ""
	if err != nil {
		w.problem = err.Error()
	}
	w.mu.Unlock()
	return err
}

func (w *Switch) set(on bool, port int) error {
	w.mu.Lock()
	server, listener, before := w.server, w.listener, w.port
	w.mu.Unlock()
	if on == (server != nil) && (!on || port == before) {
		return nil
	}
	if !on {
		w.end(server, listener)
		w.cfg.OnChange()
		w.cfg.OnPresence()
		w.cfg.OnControl()
		return nil
	}
	store, err := w.open(true)
	if err != nil {
		return err
	}
	next := New(Config{Manager: w.cfg.Manager, Access: store, App: w.cfg.App, Defaults: w.cfg.Defaults, OnChange: w.cfg.OnChange,
		OnPresence: w.cfg.OnPresence, OnControl: w.cfg.OnControl, OnNews: w.cfg.OnNews, Identify: w.cfg.Identify, drafts: w.drafts,
		comments: w.comments, OnComments: w.cfg.OnComments, Screen: w.cfg.Screen, Editors: w.cfg.Editors, ClipFiles: w.cfg.ClipFiles, Files: w.cfg.Files, Addrs: w.cfg.Addrs, Port: port, Sharing: w.cfg.Sharing})
	next.expel() // what has changed while it was off
	// Before the old port is closed, which stays if this one cannot be used.
	opened, err := w.cfg.Listen(port, next.Admit)
	if err != nil {
		return err
	}
	if server != nil {
		w.end(server, listener)
	}
	store.Log.Add(access.Event{Event: "remote-access", Result: "on"})
	w.mu.Lock()
	w.server, w.listener, w.port = next, opened, port
	next.SetWindow(w.window)
	w.mu.Unlock()
	next.expel() // what has changed since, of which only w.server is told
	go next.Serve(opened)
	if l, ok := opened.(interface{ Guests() net.Listener }); ok && w.cfg.Sharing != nil {
		go next.ServeGuests(l.Guests())
	}
	w.cfg.OnChange()
	return nil
}

func (w *Switch) end(server *Server, listener net.Listener) {
	w.mu.Lock()
	w.server, w.listener = nil, nil
	w.mu.Unlock()
	// The connections end first, so that what they have written last still arrives.
	server.Close()
	_ = listener.Close() // it can only be closed already
	server.cfg.Access.Log.Add(access.Event{Event: "remote-access", Result: "off"})
}

// Close ends all connections, because the app quits. That is not a change of the setting.
func (w *Switch) Close() {
	w.setting.Lock()
	defer w.setting.Unlock()
	if s, err := w.running(); err == nil {
		s.Close()
		w.listener.Close()
	}
	w.drafts.close()
}

// SetWindow records where the user of this computer is, see Server.SetWindow.
func (w *Switch) SetWindow(window Window) {
	w.mu.Lock()
	w.window = window
	server := w.server
	w.mu.Unlock()
	if server != nil {
		server.SetWindow(window)
	}
}

// Typed records that the user of this computer types in a terminal of it.
func (w *Switch) Typed(terminal string) {
	if s, err := w.running(); err == nil {
		s.Typed(terminal)
	}
}

// Controlled logs what has happened with control of a terminal, and tells who it concerns. It does nothing
// on nil, like Changed.
func (w *Switch) Controlled(e session.ControlEvent) {
	if w == nil {
		return
	}
	if s, err := w.running(); err == nil {
		s.Controlled(e)
	}
}

// Controls returns who has control, see Server.Controls. While remote access is off, there is nobody else.
func (w *Switch) Controls() []api.Control {
	if s, err := w.running(); err == nil {
		return s.Controls()
	}
	return []api.Control{}
}

// People returns who is here, see Server.People. While remote access is off, there is nobody.
func (w *Switch) People() []api.Someone {
	if s, err := w.running(); err == nil {
		return s.People()
	}
	return []api.Someone{}
}

// open returns the store. Without create, it is nil if remote access was never on.
func (w *Switch) open(create bool) (*devices.Store, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.store != nil {
		return w.store, nil
	}
	if !create {
		if found, err := w.cfg.Vault.Exists(); err != nil || !found {
			return nil, err
		}
	}
	store, err := devices.Open(w.cfg.Vault)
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
	} else {
		w.drafts.changed()
	}
}

// GuestsChanged ends what guests may not see anymore, see Server.GuestsChanged. It does nothing on nil, like Changed.
func (w *Switch) GuestsChanged() {
	if w == nil {
		return
	}
	if s, err := w.running(); err == nil {
		s.GuestsChanged()
	}
}

// ServeRelayed takes a connection that came over the internet, see Server.ServeRelayed.
func (w *Switch) ServeRelayed(ctx context.Context, raw net.Conn, p guests.Place) {
	if s, err := w.running(); err == nil && w.cfg.Sharing != nil {
		s.ServeRelayed(ctx, raw, p)
	}
}

// ApproveGuest lets the device of a member in over the internet, see Server.ApproveGuest.
func (w *Switch) ApproveGuest(id string) error {
	s, err := w.running()
	if err != nil {
		return err
	}
	return s.ApproveGuest(id)
}

func (w *Switch) RefuseGuest(id string) error {
	s, err := w.running()
	if err != nil {
		return err
	}
	return s.RefuseGuest(id)
}

// Port returns the port that is open, or 0 while remote access is off.
func (w *Switch) Port() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.server == nil {
		return 0
	}
	return w.port
}

// SwitchState is what the settings page shows.
type SwitchState struct {
	On bool `json:"on"`
	// Problem says why it is not on although the settings say so.
	Problem string       `json:"problem"`
	Devices []DeviceInfo `json:"devices"`
	// Blocked are the computers that were removed and cannot get in by themselves again.
	Blocked []BlockedInfo `json:"blocked"`
	// ScreenStopped means that the user has stopped sharing the screen, so that no device can open it.
	ScreenStopped bool `json:"screenStopped"`
	// ScreenClipboard means that whoever has control of the screen can copy and paste between the computers.
	ScreenClipboard bool `json:"screenClipboard"`
	State
}

// DeviceInfo is a device that the owner has approved.
type DeviceInfo struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Added time.Time `json:"added"`
	// Agents is what agents on the device may use.
	Agents AgentAccess `json:"agents"`
	// Editors tells whether editors on the device may open projects of this computer.
	Editors bool `json:"editors"`
	// Own means that it got in by itself, because an organization says that it belongs to the owner.
	Own bool `json:"own"`
}

// BlockedInfo is a computer that the owner has removed.
type BlockedInfo struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// State also has the devices while remote access is off, so that one can be removed before it is
// turned on again.
func (w *Switch) State() (SwitchState, error) {
	out := SwitchState{Devices: []DeviceInfo{}, Blocked: []BlockedInfo{}, State: State{Connections: []Connection{}, Ports: []ActivePort{}, Editors: []ActiveEditor{}}}
	store, err := w.open(false)
	if err != nil {
		return out, err
	}
	if store != nil {
		for _, d := range store.Devices() {
			out.Devices = append(out.Devices, DeviceInfo{ID: d.ID, Name: d.Name, Added: d.Added, Agents: agentAccess(w.cfg.Manager, d), Editors: d.Editors, Own: d.Via != nil})
		}
		for _, b := range store.Blocked() {
			out.Blocked = append(out.Blocked, BlockedInfo{ID: b.ID, Name: b.Name, At: b.At})
		}
		out.ScreenStopped, out.ScreenClipboard = store.ScreenStopped(), store.ScreenClipboard()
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
	return New(Config{Manager: w.cfg.Manager, Access: store, OnChange: w.cfg.OnChange, drafts: w.drafts}), nil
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

// screens returns what shares the screen while remote access is on.
func (w *Switch) screens() (*screens, error) {
	s, err := w.running()
	if err != nil {
		return nil, err
	}
	if s.screens == nil {
		return nil, screen.ErrNotSupported
	}
	return s.screens, nil
}

// SetUpScreen lets the user choose the screen that devices can open, in a dialog of the system. It returns
// once they have. control reports whether devices can use the mouse and keyboard there.
func (w *Switch) SetUpScreen(ctx context.Context) (control bool, err error) {
	x, err := w.screens()
	if err != nil {
		return false, err
	}
	return x.setUp(ctx)
}

// ShareScreen lets the user choose a screen or a window, and shares it until StopScreen.
func (w *Switch) ShareScreen(ctx context.Context, kind screen.Kind) error {
	x, err := w.screens()
	if err != nil {
		return err
	}
	return x.start(ctx, kind)
}

// StopScreen ends sharing at once. No device can open the screen again until AllowScreen or SetUpScreen.
func (w *Switch) StopScreen() error {
	x, err := w.screens()
	if err != nil {
		return err
	}
	return x.stop()
}

// AllowScreen lets devices open the screen again.
func (w *Switch) AllowScreen() error {
	x, err := w.screens()
	if err != nil {
		return err
	}
	if err := x.server.cfg.Access.SetScreenStopped(false); err != nil {
		return err
	}
	x.log(x.here("screen-allow", "ok"))
	w.cfg.OnChange()
	return nil
}

// SetScreenClipboard lets whoever has control of the screen copy and paste between the two computers.
func (w *Switch) SetScreenClipboard(on bool) error {
	x, err := w.screens()
	if err != nil {
		return err
	}
	return x.setClipboard(on)
}

// Screen returns what is shared of the screen now, or nil.
func (w *Switch) Screen() *ScreenSharing {
	x, err := w.screens()
	if err != nil {
		return nil
	}
	return x.sharing()
}

// ScreenStatus tells whether the screen can be shared, also while remote access is off. It can take a while.
func (w *Switch) ScreenStatus(ctx context.Context) screen.Status {
	if w.cfg.Screen == nil {
		return screen.Status{Problem: screen.ErrNotSupported.Error()}
	}
	return w.cfg.Screen.Status(ctx)
}

// TakeBackScreen takes control of the screen from the device that has it.
func (w *Switch) TakeBackScreen() {
	if x, err := w.screens(); err == nil {
		x.loseControl(nil, x.here("screen-control", "ok: taken back here"))
	}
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
