package client

import (
	"foxterm/internal/infra/hostkeys"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func openPorts(t *testing.T, folder string) *Ports {
	t.Helper()
	p, err := OpenPorts(hostkeys.Vault(folder))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPortsAreKept(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	p := openPorts(t, folder)
	// Nothing is written before there is something to keep.
	if err := p.Remove("pc", "shop", 5173); err != nil {
		t.Fatal(err)
	}
	if err := p.keepProjects("pc", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.removeComputer("pc"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Error("something was written", err)
	}

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.Add("pc", "shop", Port{Remote: 5173}))
	must(p.Add("pc", "shop", Port{Remote: 8000, Local: 8001}))
	must(p.Add("pc", "shop", Port{Remote: 1}))
	must(p.Add("pc", "blog", Port{Remote: 5173, Local: 8001}))
	must(p.Add("laptop", "shop", Port{Remote: 65535, Local: 65535}))
	must(p.Change("pc", "shop", Port{Remote: 5173, Local: 5200}))
	must(p.Change("pc", "shop", Port{Remote: 8000, Local: 8001})) // its own number is not taken
	must(p.Remove("pc", "shop", 1))

	p = openPorts(t, folder)
	is := func(computer, project string, want ...Port) {
		t.Helper()
		if got := p.List(computer, project); !slices.Equal(got, want) {
			t.Errorf("%s %s: %+v", computer, project, got)
		}
	}
	is("pc", "shop", Port{Remote: 5173, Local: 5200}, Port{Remote: 8000, Local: 8001})
	is("pc", "blog", Port{Remote: 5173, Local: 8001})
	is("laptop", "shop", Port{Remote: 65535, Local: 65535})

	must(p.keepProjects("pc", []string{"blog"}))
	is("pc", "shop")
	is("pc", "blog", Port{Remote: 5173, Local: 8001})
	is("laptop", "shop", Port{Remote: 65535, Local: 65535})
	must(p.removeComputer("pc"))
	p = openPorts(t, folder)
	is("pc", "blog")
	is("laptop", "shop", Port{Remote: 65535, Local: 65535})
}

func TestPortsAreRefused(t *testing.T) {
	folder := t.TempDir()
	p := openPorts(t, folder)
	for _, port := range []Port{{Remote: 5173}, {Remote: 8000, Local: 8001}} {
		if err := p.Add("pc", "shop", port); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(filepath.Join(folder, "ports.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := func(err error, message string) {
		t.Helper()
		if err == nil || err.Error() != message {
			t.Errorf("%v, not %q", err, message)
		}
	}
	const number = "Enter a port number from 1 to 65535."
	for _, port := range []Port{{}, {Remote: -1}, {Remote: 65536}, {Remote: 80, Local: -1}, {Remote: 80, Local: 65536}} {
		want(p.Add("pc", "shop", port), number)
	}
	want(p.Change("pc", "shop", Port{Remote: 5173, Local: 65536}), number)
	want(p.Add("pc", "shop", Port{Remote: 5173, Local: 9000}), "Port 5173 is already in the list of this project.")
	const taken = "Port 8001 on this computer is already chosen for port 8000."
	want(p.Add("pc", "shop", Port{Remote: 3000, Local: 8001}), taken)
	want(p.Change("pc", "shop", Port{Remote: 5173, Local: 8001}), taken)
	want(p.Change("pc", "shop", Port{Remote: 3000}), "Port 3000 is not in the list of this project.")
	if after, _ := os.ReadFile(filepath.Join(folder, "ports.json")); string(after) != string(before) {
		t.Errorf("%s", after)
	}
	if got := p.List("pc", "shop"); !slices.Equal(got, []Port{{Remote: 5173}, {Remote: 8000, Local: 8001}}) {
		t.Errorf("%+v", got)
	}
}

func TestCorruptPortsAreSetAside(t *testing.T) {
	for _, body := range []string{
		"{",
		`[{"computer":"pc","project":"shop","remote":70000}]`,
		`[{"computer":"pc","project":"shop","remote":80},{"computer":"pc","project":"shop","remote":80}]`,
		`[{"computer":"pc","remote":80}]`,
	} {
		folder := t.TempDir()
		path := filepath.Join(folder, "ports.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		p := openPorts(t, folder)
		if got := p.List("pc", "shop"); len(got) != 0 {
			t.Errorf("%s: %+v", body, got)
		}
		if err := p.Add("pc", "shop", Port{Remote: 5173}); err != nil {
			t.Fatal(err)
		}
		if kept, err := os.ReadFile(path + ".corrupt"); err != nil || string(kept) != body {
			t.Errorf("%s: %s %v", body, kept, err)
		}
	}
}

// The list belongs to projects of another computer, and goes away with them.
func TestPortsOfAComputer(t *testing.T) {
	far := newApp(t)
	folder := filepath.Join(t.TempDir(), "remote")
	cfg := ComputersConfig{Folder: hostkeys.Vault(folder), Open: far.open, OnOutput: newScreen().add, OnChange: func() {}}
	computers := NewComputers(cfg)
	t.Cleanup(computers.Close)
	far.approve()
	computer, err := computers.Add(t.Context(), "Desktop", "me@desktop", "", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "online", func() bool { return computers.List()[0].Status == Online })

	var ids []string // as the window of this computer has them
	for _, name := range []string{"here", "there", "stays"} {
		p, err := far.manager.CreateProject(name, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, computer+":"+p.ID)
	}
	eventually(t, "the projects", func() bool { return len(computers.List()[0].Projects) == 3 })
	for _, id := range ids {
		if err := computers.AddPort(id, Port{Remote: 5173}); err != nil {
			t.Fatal(err)
		}
		if err := computers.ChangePort(id, Port{Remote: 5173, Local: 5200}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{computer + ":gone", "other:" + strings.TrimPrefix(ids[0], computer+":"), "local"} {
		if err := computers.AddPort(id, Port{Remote: 80}); err == nil {
			t.Error("added to", id)
		}
	}
	list := func(c *Computers, id string) []Port {
		t.Helper()
		ports, err := c.Ports(id)
		if err != nil {
			t.Fatal(err)
		}
		return ports
	}
	kept := []Port{{Remote: 5173, Local: 5200}}

	// The list is there after a restart, also before the computer is connected again.
	computers.Close()
	computers = NewComputers(cfg)
	t.Cleanup(computers.Close)
	for _, id := range ids {
		if got := list(computers, id); !slices.Equal(got, kept) {
			t.Errorf("%s: %+v", id, got)
		}
	}
	if err := computers.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "online again", func() bool { return len(computers.List()[0].Projects) == 3 })

	// A project that is removed from here, and one that is removed on its computer.
	client, err := computers.Get(computer)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.RemoveProject(ids[0]); err != nil {
		t.Fatal(err)
	}
	eventually(t, "removed from here", func() bool { return len(list(computers, ids[0])) == 0 })
	if err := far.manager.RemoveProject(strings.TrimPrefix(ids[1], computer+":")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "removed there", func() bool { return len(list(computers, ids[1])) == 0 })
	if got := list(computers, ids[2]); !slices.Equal(got, kept) {
		t.Errorf("%+v", got)
	}
	if err := computers.RemovePort(ids[2], 5173); err != nil || len(list(computers, ids[2])) != 0 {
		t.Error("not removed", err)
	}
	if err := computers.AddPort(ids[2], Port{Remote: 3000}); err != nil {
		t.Fatal(err)
	}

	if err := computers.Remove(computer); err != nil {
		t.Fatal(err)
	}
	if got := list(computers, ids[2]); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	if got := openPorts(t, folder).list; len(got) != 0 {
		t.Errorf("still in the file: %+v", got)
	}
}
