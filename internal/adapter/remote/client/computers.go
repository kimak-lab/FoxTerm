package client

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	shared "foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/store"
)

// Computers has a connection to each computer that the user has added. Until the first one is added,
// it creates no files and starts no programs.
type Computers struct {
	cfg ComputersConfig

	// changing keeps two changes of the list apart.
	changing sync.Mutex

	mu      sync.Mutex
	hosts   *Hosts // nil if there was no list that could be read yet
	ports   *Ports // nil until it is needed
	clients map[string]*Client
	desk    *clipDesk
	place   place // where the user is, see presence.go
}

// Folder is where this computer keeps what it needs to use others. Only its user can read it.
type Folder interface {
	// DeviceKey returns the key that this computer proves itself with when it connects to others. It is
	// made the first time.
	DeviceKey() (ed25519.PrivateKey, error)
	// File is a file in the folder. Its contents survive a loss of power.
	File(name string) store.File
}

type ComputersConfig struct {
	// Folder has the lists and the key of this computer.
	Folder Folder
	// App is the version of this app.
	App  string
	Open Open
	// OnOutput is called in order for each viewer.
	OnOutput func(session.Output)
	// OnChange is called when List has changed.
	OnChange func()
	// OnPresence, if set, is called when People may have changed.
	OnPresence func()
	// OnControl, if set, is called when Controls may have changed, and OnControlNews with what has happened
	// to the control of a terminal for this computer.
	OnControl     func()
	OnControlNews func(api.News)
	// OnDraft, if set, is told what has changed in a shared draft that was opened, see Config.OnDraft.
	OnDraft func(api.DraftState)
	// OnComments, if set, is called when CommentCounts may have changed.
	OnComments func()
	// OnProjects, if set, is told all projects of a computer, with its IDs, each time it sends them, and
	// none once it is removed.
	OnProjects func(computer string, projects []session.Project)

	// Clipboard is the one of this computer, for copying and pasting between it and one whose screen a window
	// shows. Without it, or without ClipFiles for files, that does not work.
	Clipboard LocalClipboard
	ClipFiles shared.ClipFileSystem
	// Internet reaches computers over the internet too. It can be nil.
	Internet *Internet
}

func NewComputers(cfg ComputersConfig) *Computers {
	return &Computers{cfg: cfg, clients: map[string]*Client{}, desk: newDesk(cfg.Clipboard, cfg.ClipFiles)}
}

// Start connects to the computers that were added earlier.
func (c *Computers) Start() error {
	c.changing.Lock()
	defer c.changing.Unlock()
	hosts, err := c.open()
	if err != nil {
		return err
	}
	for _, h := range hosts.List() {
		if err := c.start(hosts, h); err != nil {
			return err
		}
	}
	return nil
}

// Close ends all connections, because the app quits.
func (c *Computers) Close() {
	c.changing.Lock()
	defer c.changing.Unlock()
	c.mu.Lock()
	clients := c.clients
	c.clients = map[string]*Client{}
	c.mu.Unlock()
	var all sync.WaitGroup
	for _, one := range clients {
		all.Go(one.Close)
	}
	all.Wait()
}

func (c *Computers) open() (*Hosts, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hosts == nil {
		hosts, err := OpenHosts(c.cfg.Folder)
		if err != nil {
			return nil, err
		}
		c.hosts = hosts
	}
	return c.hosts, nil
}

func (c *Computers) openPorts() (*Ports, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ports == nil {
		ports, err := OpenPorts(c.cfg.Folder)
		if err != nil {
			return nil, err
		}
		c.ports = ports
	}
	return c.ports, nil
}

// keepPorts forgets the ports of projects that are gone, also if they were removed on the host.
func (c *Computers) keepPorts(computer string, projects []session.Project) {
	ids := make([]string, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	ports, err := c.openPorts()
	if err == nil {
		err = ports.keepProjects(computer, ids)
	}
	if err != nil {
		log.Printf("cannot remove the ports of projects that are gone: %v", err)
	}
}

// Ports returns the ports that the user has added to a project of another computer.
func (c *Computers) Ports(projectID string) ([]Port, error) {
	ports, err := c.openPorts()
	if err != nil {
		return nil, err
	}
	computer, project, _ := strings.Cut(projectID, ":")
	return ports.List(computer, project), nil
}

// AddPort adds a port to a project of another computer. It does not turn the port on.
func (c *Computers) AddPort(projectID string, port Port) error {
	return c.changePorts(projectID, func(ports *Ports, computer, project string) error {
		one, err := c.Get(computer)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(one.Projects(), func(p session.Project) bool { return p.ID == projectID }) {
			return errors.New("This project is no longer there.")
		}
		return ports.Add(computer, project, port)
	})
}

// ChangePort changes the port of a project that has the same number on the other computer. If it is
// on with another number here than the chosen one, or with a chosen number that is not chosen anymore,
// it is turned off.
func (c *Computers) ChangePort(projectID string, port Port) error {
	return c.changePorts(projectID, func(ports *Ports, computer, project string) error {
		if err := ports.Change(computer, project, port); err != nil {
			return err
		}
		if one, err := c.Get(computer); err == nil {
			one.forward.change(project, port)
		}
		return nil
	})
}

// RemovePort removes the port with this number on the other computer from a project, and turns it off.
func (c *Computers) RemovePort(projectID string, remote int) error {
	return c.changePorts(projectID, func(ports *Ports, computer, project string) error {
		if err := ports.Remove(computer, project, remote); err != nil {
			return err
		}
		if one, err := c.Get(computer); err == nil {
			one.forward.turnOff(project, remote)
		}
		return nil
	})
}

// TurnOnPort turns on a port that is in the list of a project. It does not wait until the port is open
// here: State.Ports says how that goes. Only the app window may call this.
func (c *Computers) TurnOnPort(projectID string, remote int) error {
	c.changing.Lock()
	defer c.changing.Unlock()
	ports, err := c.openPorts()
	if err != nil {
		return err
	}
	computer, project, _ := strings.Cut(projectID, ":")
	one, err := c.Get(computer)
	if err != nil {
		return err
	}
	list := ports.List(computer, project)
	i := slices.IndexFunc(list, func(p Port) bool { return p.Remote == remote })
	if i < 0 {
		return fmt.Errorf("Port %d is not in the list of this project.", remote)
	}
	return one.forward.turnOn(project, list[i])
}

// TurnOffPort turns a port off, and frees its number here.
func (c *Computers) TurnOffPort(projectID string, remote int) error {
	computer, project, _ := strings.Cut(projectID, ":")
	one, err := c.Get(computer)
	if err != nil {
		return err
	}
	one.forward.turnOff(project, remote)
	return nil
}

func (c *Computers) changePorts(projectID string, change func(ports *Ports, computer, project string) error) error {
	c.changing.Lock()
	defer c.changing.Unlock()
	ports, err := c.openPorts()
	if err != nil {
		return err
	}
	computer, project, _ := strings.Cut(projectID, ":")
	if err := change(ports, computer, project); err != nil {
		return err
	}
	c.cfg.OnChange()
	return nil
}

func (c *Computers) start(hosts *Hosts, h Host) error {
	key, err := c.cfg.Folder.DeviceKey()
	if err != nil {
		return err
	}
	one := Start(Config{
		Host: h, Key: key, desk: c.desk, own: c.way(h), onWhere: c.keepWhere, App: c.cfg.App, Open: c.cfg.Open, OnOutput: c.cfg.OnOutput, OnChange: c.cfg.OnChange,
		OnPresence: c.cfg.OnPresence, OnControl: c.cfg.OnControl, OnControlNews: c.cfg.OnControlNews,
		OnDraft:    c.cfg.OnDraft,
		OnComments: c.cfg.OnComments,
		OnProjects: func(projects []session.Project) {
			c.keepPorts(h.ID, projects)
			c.onProjects(h.ID, projects)
		},
	})
	c.mu.Lock()
	c.clients[h.ID] = one
	one.SetPresence(c.place.on(h.ID))
	c.mu.Unlock()
	return nil
}

func (c *Computers) way(h Host) *ownWay {
	if c.cfg.Internet == nil {
		return nil
	}
	return &ownWay{internet: c.cfg.Internet, last: h.Device}
}

func (c *Computers) onProjects(computer string, projects []session.Project) {
	if c.cfg.OnProjects != nil {
		c.cfg.OnProjects(computer, projects)
	}
}

func (c *Computers) stop(id string) {
	c.mu.Lock()
	one := c.clients[id]
	delete(c.clients, id)
	c.mu.Unlock()
	if one != nil {
		one.Close()
	}
}

// List returns the computers in the order in which they were added.
func (c *Computers) List() []State {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []State{}
	if c.hosts == nil {
		return out
	}
	for _, h := range c.hosts.List() {
		if one := c.clients[h.ID]; one != nil {
			out = append(out, one.State())
		}
	}
	return out
}

// Get returns the connection to a computer.
func (c *Computers) Get(id string) (*Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	one := c.clients[id]
	if one == nil {
		return nil, errors.New("This computer is no longer in the list.")
	}
	return one, nil
}

// Add asks for approval on another computer, and connects to it. It waits until the user has decided
// there. onCode gets the code that both computers must show.
func (c *Computers) Add(ctx context.Context, name, address string, onCode func(string)) (string, error) {
	name, address = access.CleanName(name), withoutSSH(strings.TrimSpace(address))
	if _, _, err := ParseAddress(address); err != nil {
		return "", err
	}
	hosts, err := c.open()
	if err != nil {
		return "", err
	}
	// Before the user goes to the other computer, not after.
	known := func(match func(Host) bool) (old Host) {
		if i := slices.IndexFunc(hosts.List(), match); i >= 0 {
			old = hosts.List()[i]
		}
		return old
	}
	if err := hosts.CheckName(known(func(h Host) bool { return h.Address == address }).ID, name); err != nil {
		return "", err
	}
	key, err := c.cfg.Folder.DeviceKey()
	if err != nil {
		return "", err
	}
	device, _ := os.Hostname()
	h, err := Pair(ctx, Config{Host: Host{Name: name, Address: address}, Key: key, App: c.cfg.App, Open: c.cfg.Open}, device, onCode)
	if err != nil {
		return "", err
	}

	c.changing.Lock()
	defer c.changing.Unlock()
	// The same computer again gets the new name and address, and is not listed twice.
	if old := known(func(o Host) bool { return o.Key.Equal(h.Key) }); old.ID != "" {
		h.ID, h.Device, h.Nearby = old.ID, old.Device, old.Nearby
	}
	if err := hosts.Put(h); err != nil {
		return "", err
	}
	c.stop(h.ID)
	if err := c.start(hosts, h); err != nil {
		return "", err
	}
	c.cfg.OnChange()
	return h.ID, nil
}

// SetEditors lets editors here open projects of a computer, or not. Package editorgate has to be told, see WithEditors.
func (c *Computers) SetEditors(id string, on bool) error {
	c.changing.Lock()
	defer c.changing.Unlock()
	hosts, err := c.open()
	if err != nil {
		return err
	}
	list := hosts.List()
	i := slices.IndexFunc(list, func(h Host) bool { return h.ID == id })
	if i < 0 {
		return errors.New("This computer was removed.")
	}
	list[i].Editors = on
	if err := hosts.Put(list[i]); err != nil {
		return err
	}
	c.mu.Lock()
	one := c.clients[id]
	c.mu.Unlock()
	if one != nil {
		one.mu.Lock()
		one.host.Editors = on
		one.mu.Unlock()
	}
	c.cfg.OnChange()
	return nil
}

// WithEditors returns the IDs of the computers that SetEditors has turned editors on for.
func (c *Computers) WithEditors() ([]string, error) {
	hosts, err := c.open()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, h := range hosts.List() {
		if h.Editors {
			out = append(out, h.ID)
		}
	}
	return out, nil
}

// Name returns what the user calls a computer, or "" if there is none.
func (c *Computers) Name(id string) string {
	one, err := c.Get(id)
	if err != nil {
		return ""
	}
	return one.State().Name
}

// Remove disconnects from a computer and forgets it, with its ports. Its terminals keep running there.
func (c *Computers) Remove(id string) error {
	c.changing.Lock()
	defer c.changing.Unlock()
	hosts, err := c.open()
	if err != nil {
		return err
	}
	if err := hosts.Remove(id); err != nil {
		return err
	}
	c.stop(id)
	c.onProjects(id, nil)
	c.cfg.OnChange()
	ports, err := c.openPorts()
	if err != nil {
		return err
	}
	return ports.removeComputer(id)
}
