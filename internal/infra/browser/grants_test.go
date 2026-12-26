package browser

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
	"foxterm/internal/domain/session"
)

// madeProjects are the projects of a made-up computer, by ID.
type madeProjects struct {
	mu       sync.Mutex
	projects map[string]string
}

func newProjects(t *testing.T) *madeProjects {
	return &madeProjects{projects: map[string]string{"shop": t.TempDir(), "blog": t.TempDir()}}
}

func (c *madeProjects) folder(id string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	path, ok := c.projects[id]
	return path, ok
}

// move puts a project in a folder, or removes it with an empty one.
func (c *madeProjects) move(id, path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.projects = maps.Clone(c.projects); path == "" {
		delete(c.projects, id)
	} else {
		c.projects[id] = path
	}
}

func (c *madeProjects) chosen(ids ...string) browser.Access {
	a := browser.Access{}
	for _, id := range ids {
		path, _ := c.folder(id)
		a.Projects = append(a.Projects, browser.AllowedProject{ID: id, Path: path})
	}
	return a
}

// session is one of an AI CLI in the folder of a project.
func (c *madeProjects) session(project string) session.Info {
	path, _ := c.folder(project)
	return session.Info{ProjectID: project, Project: project, Name: "api", Kind: session.Claude, Cwd: path}
}

func allow(t *testing.T, g *Grants, profile string, a browser.Access) bool {
	t.Helper()
	taken, err := g.Set(profile, a)
	if err != nil {
		t.Fatal(err)
	}
	return taken
}

// wantAccess checks both ways to ask.
func wantAccess(t *testing.T, g *Grants, profile string, i session.Info, want bool) {
	t.Helper()
	grant, err := g.Grant(profile, i)
	if got := err == nil; got != want {
		t.Errorf("Grant for %+v: %v, want %v", i, err, want)
	}
	if want && !grant.valid() {
		t.Errorf("%+v is not valid", grant)
	}
	if got := slices.ContainsFunc(g.Allowed(i), func(p browser.Profile) bool { return p.ID == profile }); got != want {
		t.Errorf("Allowed for %+v: %v, want %v", i, got, want)
	}
}

func TestNothingIsAllowedAtFirst(t *testing.T) {
	folder, p := newProfiles(t)
	c := newProjects(t)
	g := OpenGrants(p, c.folder)
	for _, kind := range []browser.Kind{browser.ForAgents, browser.Personal} {
		profile := create(t, p, string(kind), kind)
		if a := g.Access(profile.ID); !a.None() {
			t.Errorf("%+v", a)
		}
		wantAccess(t, g, profile.ID, c.session("shop"), false)
	}
	if g.Warning() != "" {
		t.Error(g.Warning())
	}
	wantGone(t, filepath.Join(folder, grantsFile))
}

func TestGrantsStayAfterRestart(t *testing.T) {
	folder, p := newProfiles(t)
	c := newProjects(t)
	agent, all := create(t, p, "Agent", browser.ForAgents), create(t, p, "All", browser.ForAgents)
	g := OpenGrants(p, c.folder)
	allow(t, g, agent.ID, c.chosen("shop"))
	allow(t, g, all.ID, browser.Access{All: true, Projects: c.chosen("shop").Projects})

	again := OpenGrants(open(t, folder), c.folder)
	if again.Warning() != "" {
		t.Fatal(again.Warning())
	}
	if a := again.Access(agent.ID); a.All || !slices.Equal(a.Projects, c.chosen("shop").Projects) {
		t.Errorf("%+v", a)
	}
	if a := again.Access(all.ID); !a.All || len(a.Projects) != 0 {
		t.Errorf("%+v", a)
	}
	wantAccess(t, again, agent.ID, c.session("shop"), true)
	wantAccess(t, again, agent.ID, c.session("blog"), false)
	// All includes projects that are added later.
	c.move("new", t.TempDir())
	wantAccess(t, again, all.ID, c.session("new"), true)
	wantAccess(t, again, agent.ID, c.session("new"), false)

	// Taking it back stays too.
	if !allow(t, again, agent.ID, browser.Access{}) {
		t.Error("nothing was taken")
	}
	wantAccess(t, OpenGrants(open(t, folder), c.folder), agent.ID, c.session("shop"), false)
}

func TestWhichSessionsGetAGrant(t *testing.T) {
	_, p := newProfiles(t)
	c := newProjects(t)
	profile := create(t, p, "Agent", browser.ForAgents)
	g := OpenGrants(p, c.folder)
	allow(t, g, profile.ID, c.chosen("shop"))
	shop, _ := c.folder("shop")
	blog, _ := c.folder("blog")

	with := func(change func(*session.Info)) session.Info {
		i := c.session("shop")
		change(&i)
		return i
	}
	wantAccess(t, g, profile.ID, c.session("shop"), true)
	wantAccess(t, g, profile.ID, with(func(i *session.Info) { i.Kind = session.Codex }), true)
	wantAccess(t, g, profile.ID, with(func(i *session.Info) { i.Cwd = filepath.Join(shop, "src") }), true)
	for name, i := range map[string]session.Info{
		"another project": c.session("blog"),
		"a shell":         with(func(i *session.Info) { i.Kind = session.Shell }),
		// FR-12: whatever the project says.
		"opened by another computer": with(func(i *session.Info) { i.Origin = &session.Origin{Device: "d", Name: "laptop"} }),
		"in another folder":          with(func(i *session.Info) { i.Cwd = blog }),
		"in the folder above":        with(func(i *session.Info) { i.Cwd = filepath.Dir(shop) }),
		"out of it again":            with(func(i *session.Info) { i.Cwd = shop + string(filepath.Separator) + ".." }),
		"without a folder":           with(func(i *session.Info) { i.Cwd = "" }),
		"no such project":            with(func(i *session.Info) { i.ProjectID = "gone" }),
	} {
		t.Run(name, func(t *testing.T) { wantAccess(t, g, profile.ID, i, false) })
	}
	allow(t, g, profile.ID, browser.Access{All: true})
	wantAccess(t, g, profile.ID, with(func(i *session.Info) { i.Origin = &session.Origin{Device: "d"} }), false)
	wantAccess(t, g, "0000000000000000", c.session("shop"), false)
}

func TestMovedProjectIsNotAllowed(t *testing.T) {
	_, p := newProfiles(t)
	c := newProjects(t)
	profile := create(t, p, "Agent", browser.ForAgents)
	g := OpenGrants(p, c.folder)
	allow(t, g, profile.ID, c.chosen("shop"))
	before := c.session("shop")
	grant, err := g.Grant(profile.ID, before)
	if err != nil {
		t.Fatal(err)
	}
	old := before.Cwd

	c.move("shop", t.TempDir())
	if grant.stands() {
		t.Error("the grant stands in another folder")
	}
	// Neither the session that is still in the old folder, nor one in the new one.
	wantAccess(t, g, profile.ID, before, false)
	wantAccess(t, g, profile.ID, c.session("shop"), false)
	// Moving it back is the folder that the user saw.
	c.move("shop", old)
	if !grant.stands() {
		t.Error("the grant does not stand in its folder")
	}
	c.move("shop", "")
	if grant.stands() {
		t.Error("the grant of a removed project stands")
	}

	// With all projects, a session that stayed behind does not count either.
	c.move("shop", old)
	allow(t, g, profile.ID, browser.Access{All: true})
	c.move("shop", t.TempDir())
	wantAccess(t, g, profile.ID, before, false)
	wantAccess(t, g, profile.ID, c.session("shop"), true)
}

func TestSetChecksTheProjects(t *testing.T) {
	_, p := newProfiles(t)
	c := newProjects(t)
	profile := create(t, p, "Agent", browser.ForAgents)
	g := OpenGrants(p, c.folder)
	seen := c.chosen("shop")

	if _, err := g.Set(profile.ID, browser.Access{Projects: []browser.AllowedProject{{ID: "gone", Path: t.TempDir()}}}); err == nil {
		t.Error("a project that does not exist")
	}
	c.move("shop", t.TempDir())
	if _, err := g.Set(profile.ID, seen); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("a project that the user saw in another folder: %v", err)
	}
	if a := g.Access(profile.ID); !a.None() {
		t.Errorf("%+v", a)
	}
	if _, err := g.Set("0000000000000000", browser.Access{All: true}); err != browser.ErrNoProfile {
		t.Errorf("got %v", err)
	}
	twice := c.chosen("shop", "shop")
	allow(t, g, profile.ID, twice)
	if a := g.Access(profile.ID); len(a.Projects) != 1 {
		t.Errorf("%+v", a)
	}
}

func TestWhatIsTaken(t *testing.T) {
	_, p := newProfiles(t)
	c := newProjects(t)
	profile := create(t, p, "Agent", browser.ForAgents)
	g := OpenGrants(p, c.folder)
	for i, step := range []struct {
		to    browser.Access
		taken bool
	}{
		{browser.Access{}, false},
		{c.chosen("shop"), false},
		{c.chosen("shop", "blog"), false},
		{c.chosen("blog", "shop"), false},
		{c.chosen("blog"), true},
		{c.chosen("shop"), true},
		{browser.Access{All: true}, false},
		{browser.Access{All: true}, false},
		{c.chosen("shop", "blog"), true},
		{browser.Access{}, true},
	} {
		if taken := allow(t, g, profile.ID, step.to); taken != step.taken {
			t.Errorf("step %d: taken %v", i, taken)
		}
	}
}

// A profile that has been opened as a personal one cannot be allowed, whatever the list on disk says.
func TestPersonalProfileIsNeverAllowed(t *testing.T) {
	folder, p := newProfiles(t)
	c := newProjects(t)
	personal := create(t, p, "Mine", browser.Personal)
	used := create(t, p, "Used", browser.ForAgents)
	if err := p.SetKind(used.ID, browser.Personal); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Use(used.ID); err != nil {
		t.Fatal(err)
	}
	g := OpenGrants(p, c.folder)
	for _, id := range []string{personal.ID, used.ID} {
		if _, err := g.Set(id, c.chosen("shop")); err != browser.ErrWasPersonal {
			t.Errorf("got %v", err)
		}
	}
	// A list that names them, as if FoxTerm had written it.
	named := map[string]browser.Access{personal.ID: {All: true}, used.ID: c.chosen("shop")}
	if err := g.save(named, nil, false); err != nil {
		t.Fatal(err)
	}
	again := OpenGrants(open(t, folder), c.folder)
	if again.Warning() != "" {
		t.Fatal(again.Warning())
	}
	for _, id := range []string{personal.ID, used.ID} {
		if a := again.Access(id); !a.None() {
			t.Errorf("%+v", a)
		}
		wantAccess(t, again, id, c.session("shop"), false)
	}
	// And the next change drops them.
	agent := create(t, again.profiles, "Agent", browser.ForAgents)
	allow(t, again, agent.ID, c.chosen("shop"))
	disk, err := again.load()
	if err != nil || len(disk.Profiles) != 1 {
		t.Errorf("%v %v", disk.Profiles, err)
	}
}

// An agent that can write any file, but cannot run code, cannot allow itself anything.
func TestListThatSomethingElseWrote(t *testing.T) {
	folder, p := newProfiles(t)
	c := newProjects(t)
	profile := create(t, p, "Agent", browser.ForAgents)
	list := filepath.Join(folder, grantsFile)
	key := filepath.Join(folder, grantsKeyFile)
	forged := `{"profiles":{"` + profile.ID + `":{"all":true}}}`
	read := func(path string) string {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	refused := func(name string) {
		t.Helper()
		g := OpenGrants(p, c.folder)
		if g.Warning() != warnDamaged {
			t.Errorf("%s: the warning is %q", name, g.Warning())
		}
		wantAccess(t, g, profile.ID, c.session("shop"), false)
		wantAccess(t, g, profile.ID, c.session("blog"), false)
	}

	write(t, list, forged)
	refused("a list without a key")
	write(t, key, strings.Repeat("k", grantsKeySize))
	refused("a list without a code")
	write(t, list, "not a list")
	refused("not a list")

	g := OpenGrants(p, c.folder)
	// Deleting a profile, which forgets who may use it, does not quietly replace such a list.
	allow(t, g, profile.ID, browser.Access{})
	if g.Warning() != warnDamaged || read(list) != "not a list" {
		t.Error("the list was written without a choice of the user")
	}
	allow(t, g, profile.ID, c.chosen("shop"))
	if g.Warning() != "" {
		t.Error(g.Warning())
	}
	ours := read(list)
	var disk grantsOnDisk
	if err := json.Unmarshal([]byte(ours), &disk); err != nil {
		t.Fatal(err)
	}
	disk.Profiles[profile.ID] = browser.Access{All: true}
	changed, _ := json.Marshal(disk)
	write(t, list, string(changed))
	refused("our list with another choice")
	// The list is read once, so a change of the file does nothing while FoxTerm runs.
	wantAccess(t, g, profile.ID, c.session("shop"), true)
	wantAccess(t, g, profile.ID, c.session("blog"), false)

	// An earlier list does not come back by itself.
	write(t, list, ours)
	allow(t, g, profile.ID, browser.Access{})
	write(t, list, ours)
	refused("an earlier list")

	if info, err := os.Stat(key); err != nil || info.Size() != grantsKeySize || filepath.Separator == '/' && info.Mode().Perm() != 0o600 {
		t.Errorf("the key: %v %v", info, err)
	}
}

// What the user takes back is gone, also if that cannot be saved.
func TestTakingBackWithoutSaving(t *testing.T) {
	folder, p := newProfiles(t)
	c := newProjects(t)
	profile := create(t, p, "Agent", browser.ForAgents)
	g := OpenGrants(p, c.folder)
	allow(t, g, profile.ID, c.chosen("shop"))
	// A folder where the key is written makes saving fail.
	key := filepath.Join(folder, grantsKeyFile)
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(key, 0o700); err != nil {
		t.Fatal(err)
	}
	if taken, err := g.Set(profile.ID, c.chosen("shop", "blog")); err == nil || taken {
		t.Errorf("allowing: %v %v", taken, err)
	}
	wantAccess(t, g, profile.ID, c.session("blog"), false)
	if taken, err := g.Set(profile.ID, browser.Access{}); err == nil || !taken {
		t.Errorf("taking back: %v %v", taken, err)
	}
	wantAccess(t, g, profile.ID, c.session("shop"), false)
	wantAccess(t, OpenGrants(p, c.folder), profile.ID, c.session("shop"), false)
}

// What the user takes away cuts off the agents that had it, and no others.
func TestEnforce(t *testing.T) {
	f := newFake(t)
	c := newProjects(t)
	g := OpenGrants(f.p, c.folder)
	allow(t, g, f.profile.ID, c.chosen("shop", "blog"))
	openFor := func(project string) *Session {
		t.Helper()
		grant, err := g.Grant(f.profile.ID, c.session(project))
		if err != nil {
			t.Fatal(err)
		}
		s, err := f.bridge.Open(grant)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	shop, blog := openFor("shop"), openFor("blog")
	address, authorization := endpoint(t, shop)
	a := dial(t, shop)
	a.attach()
	if uses := f.bridge.Uses(); len(uses) != 1 || uses[0].Holder != "shop/api" {
		t.Errorf("%+v", uses)
	}

	// Nothing has changed.
	f.bridge.Enforce()
	if failed := failure(a.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}

	c.move("shop", t.TempDir())
	f.bridge.Enforce()
	if !a.closed(time.Second) {
		t.Error("the agent of the project that moved is still connected")
	}
	if !strings.Contains(f.received(), `"method":"Browser.close"`) {
		t.Error("the browser was not closed")
	}
	if failed := failure(dialAt(t, address, authorization).call("Browser.getVersion", "", "")); failed != whyRevoked {
		t.Errorf("got %q", failed)
	}
	wantGone(t, shop.Config())
	// The other project keeps its access.
	b := dial(t, blog)
	if failed := failure(b.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}

	if !allow(t, g, f.profile.ID, c.chosen("shop")) {
		t.Fatal("nothing was taken")
	}
	f.bridge.Enforce()
	if !b.closed(time.Second) {
		t.Error("the agent of the project that was taken away is still connected")
	}
	wantGone(t, blog.Config())
	if _, err := g.Grant(f.profile.ID, c.session("blog")); err == nil {
		t.Error("a new grant for it")
	}
}

// A grant that no longer stands is refused at the next connection, also if nothing has called Enforce.
func TestGrantIsCheckedAtEveryConnection(t *testing.T) {
	f := newFake(t)
	c := newProjects(t)
	g := OpenGrants(f.p, c.folder)
	allow(t, g, f.profile.ID, c.chosen("shop"))
	grant, err := g.Grant(f.profile.ID, c.session("shop"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.bridge.Open(grant)
	if err != nil {
		t.Fatal(err)
	}
	allow(t, g, f.profile.ID, browser.Access{})
	if failed := failure(dial(t, s).call("Browser.getVersion", "", "")); failed != whyRevoked {
		t.Errorf("got %q", failed)
	}
	if _, err := f.bridge.Open(grant); err == nil {
		t.Error("the grant opened the browser again")
	}
}
