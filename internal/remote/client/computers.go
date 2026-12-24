package client

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"

	"foxterm/internal/remote/access"
	"foxterm/internal/session"
)

// Computers has a connection to each computer that the user has added. Until the first one is added,
// it creates no files and starts no programs.
type Computers struct {
	cfg ComputersConfig

	// changing keeps two changes of the list apart.
	changing sync.Mutex

	mu      sync.Mutex
	hosts   *Hosts // nil if there was no list that could be read yet
	clients map[string]*Client
}

type ComputersConfig struct {
	// Folder has the list and the key of this computer. See package access.
	Folder string
	// App is the version of this app.
	App  string
	Open Open
	// OnOutput is called in order for each viewer.
	OnOutput func(session.Output)
	// OnChange is called when List has changed.
	OnChange func()
}

func NewComputers(cfg ComputersConfig) *Computers {
	return &Computers{cfg: cfg, clients: map[string]*Client{}}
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

func (c *Computers) start(hosts *Hosts, h Host) error {
	key, err := access.DeviceKey(c.cfg.Folder)
	if err != nil {
		return err
	}
	one := Start(Config{
		Host: h, Key: key, App: c.cfg.App, Open: c.cfg.Open, OnOutput: c.cfg.OnOutput, OnChange: c.cfg.OnChange,
		OnCommand: func(command string) { _ = hosts.SetCommand(h.ID, command) },
	})
	c.mu.Lock()
	c.clients[h.ID] = one
	c.mu.Unlock()
	return nil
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
// there. onCode gets the code that both computers must show. command can be empty.
func (c *Computers) Add(ctx context.Context, name, address, command string, onCode func(string)) (string, error) {
	name, address = access.CleanName(name), strings.TrimSpace(address)
	if err := CheckAddress(address); err != nil {
		return "", err
	}
	hosts, err := c.open()
	if err != nil {
		return "", err
	}
	// Before the user goes to the other computer, not after.
	known := func(match func(Host) bool) (id string) {
		if i := slices.IndexFunc(hosts.List(), match); i >= 0 {
			id = hosts.List()[i].ID
		}
		return id
	}
	if err := hosts.CheckName(known(func(h Host) bool { return h.Address == address }), name); err != nil {
		return "", err
	}
	key, err := access.DeviceKey(c.cfg.Folder)
	if err != nil {
		return "", err
	}
	device, _ := os.Hostname()
	h, err := Pair(ctx, Config{Host: Host{Name: name, Address: address, Command: strings.TrimSpace(command)}, Key: key, App: c.cfg.App, Open: c.cfg.Open}, device, onCode)
	if err != nil {
		return "", err
	}

	c.changing.Lock()
	defer c.changing.Unlock()
	// The same computer again gets the new name and address, and is not listed twice.
	if id := known(func(o Host) bool { return o.Key.Equal(h.Key) }); id != "" {
		h.ID = id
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

// Remove disconnects from a computer and forgets it. Its terminals keep running there.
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
	c.cfg.OnChange()
	return nil
}
