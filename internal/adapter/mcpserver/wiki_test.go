package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/wiki"
	"foxterm/internal/infra/socket"
	"foxterm/internal/infra/wikifiles"
	wikis "foxterm/internal/usecase/wiki"
	"foxterm/protocol/api"
)

// wikiServer has the pages of several organizations.
type wikiServer struct {
	mu     sync.Mutex
	pages  map[string]map[string]api.WikiPage
	change int64
}

func (f *wikiServer) call(_ context.Context, _, method, path string, in, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	path, query, _ := strings.Cut(path, "?")
	after, _ := strconv.ParseInt(strings.TrimPrefix(query, api.ParamAfter+"="), 10, 64)
	org, rest, _ := strings.Cut(strings.TrimPrefix(path, "/v1/organizations/"), "/wiki")
	body, _ := json.Marshal(in)
	answer := func(v any) error {
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, out)
	}
	pages := f.pages[org]
	switch {
	case method == "GET" && rest == "":
		c := api.WikiChanges{Tag: "t"}
		for _, p := range pages {
			if p.Change > after {
				c.Pages = append(c.Pages, p)
			}
		}
		slices.SortFunc(c.Pages, func(a, b api.WikiPage) int { return int(a.Change - b.Change) })
		return answer(c)
	case method == "POST":
		var r api.NewWikiPages
		_ = json.Unmarshal(body, &r)
		for _, p := range r.Pages {
			f.change++
			pages[p.ID] = api.WikiPage{ID: p.ID, Parent: p.Parent, Title: p.Title, Body: p.Body, Agent: p.Agent, Revision: 1, Change: f.change}
		}
		return nil
	case method == "PUT":
		var r api.SaveWikiPage
		_ = json.Unmarshal(body, &r)
		id := strings.TrimPrefix(rest, "/pages/")
		f.change++
		p := pages[id]
		p.Body, p.Agent, p.Revision, p.Change = r.Body, r.Agent, p.Revision+1, f.change
		pages[id] = p
		return answer(api.WikiSaved{Revision: p.Revision})
	}
	return errors.New(method + path)
}

// wikiHarness has the projects shop and blog, of two organizations that each have a page called Deploy.
type wikiHarness struct {
	*harness
	server  *wikiServer
	wiki    *wikis.Service
	address string
	user    *switches
	bots    fakeBots
	folder  map[string]string
	page    map[string]string
	home    map[string]string // the organization of each project
}

func newWikiHarness(t *testing.T) *wikiHarness {
	t.Helper()
	h := &wikiHarness{harness: newHarness(t), server: &wikiServer{pages: map[string]map[string]api.WikiPage{}}, user: &switches{}, bots: fakeBots{}, folder: map[string]string{}, page: map[string]string{}, home: map[string]string{}}
	versions := map[string]string{}
	for _, name := range []string{"shop", "blog"} {
		h.folder[name] = folder(t, name)
		p, err := h.manager.CreateProject(name, h.folder[name])
		if err != nil {
			t.Fatal(err)
		}
		h.home[p.ID] = name
		h.page[name], versions[name] = rand.Text(), "t.1"
		h.server.pages[name] = map[string]api.WikiPage{h.page[name]: {ID: h.page[name], Title: "Deploy", Body: "of the " + name + "\nstep one", Revision: 3, Change: 1, Editor: "Rani"}}
	}
	h.server.change = 1
	h.wiki = wikis.New(wikis.Config{
		Store: wikifiles.Store(filepath.Join(t.TempDir(), "wiki")), Folders: wikifiles.Folders{}, Call: h.server.call, Refuse: h.manager.Locked, NewID: rand.Text, AskWait: 10 * time.Second,
		Home: func(project string) (wikis.Home, error) {
			return wikis.Home{Place: wiki.Place{Account: "me", Org: h.home[project]}, Name: "Org of the " + h.home[project]}, nil
		},
	})
	t.Cleanup(h.wiki.Close)
	h.wiki.News("me", versions, nil)
	dir, err := os.MkdirTemp("", "aci") // short, as in newHarness
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	h.address = filepath.Join(dir, "s")
	l, ok, err := socket.Listen(h.address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { l.Close() })
	go control.Serve(l, h.manager, h.bots, nil, &fakeOrganizations{shown: "Personal"}, h.wiki, h.user.on, func() {})
	for _, name := range []string{"shop", "blog"} {
		for deadline := time.Now().Add(5 * time.Second); ; {
			if v, err := h.wiki.Look("me", name); err == nil && v.Ready {
				break
			} else if time.Now().After(deadline) {
				t.Fatal("no copy", err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	return h
}

// fakeBots has the bot of each process.
type fakeBots map[int]bot.Agent

func (b fakeBots) AgentOf(pids []int) (bot.Agent, bool) {
	for _, pid := range pids {
		if a, ok := b[pid]; ok {
			return a, true
		}
	}
	return bot.Agent{}, false
}

// as makes h.mcp the one of an agent.
func (h *wikiHarness) as(child bool, who control.Caller) {
	h.t.Helper()
	h.client = control.NewClient(h.address).As(func() control.Caller { return who })
	h.mcp = connectWith(h.t, h.client, child, false, everyTool)
}

// answer waits for the question, and decides.
func (h *wikiHarness) decide(agree bool) wikis.Asked {
	h.t.Helper()
	for range 1000 {
		if list, err := h.wiki.Questions(); err != nil {
			h.t.Fatal(err)
		} else if len(list) == 1 {
			q, err := h.wiki.Question(list[0].ID)
			if err == nil {
				err = h.wiki.Answer(h.t.Context(), q.ID, agree)
			}
			if err != nil {
				h.t.Error(err)
			}
			return q
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatal("no question")
	return wikis.Asked{}
}

// later calls a tool that waits for the user.
func (h *wikiHarness) later(want, tool string, a args) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		r, err := h.mcp.CallTool(h.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: a})
		if err != nil {
			h.t.Error(err)
		} else if text := r.Content[0].(*mcp.TextContent).Text; !regexp.MustCompile(want).MatchString(text) {
			h.t.Errorf("%s: %s", tool, text)
		}
	}()
	return done
}

// The rest could open a session in a session, without an end.
func TestChildSessionOnlyHasTheWikiAndMessages(t *testing.T) {
	t.Parallel()
	want := []agenttools.Name{agenttools.ListPeers, agenttools.SendMessage, agenttools.WikiRead, agenttools.WikiSearch, agenttools.WikiWrite}
	for _, client := range []string{"claude-code", "codex-mcp-client"} {
		for _, remote := range []bool{false, true} {
			// Also if the user has turned on everything.
			server := New("test", control.NewClient("x"), nil, true, remote, everyTool)
			a, b := mcp.NewInMemoryTransports()
			if _, err := server.Connect(t.Context(), a, nil); err != nil {
				t.Fatal(err)
			}
			c, err := mcp.NewClient(&mcp.Implementation{Name: client}, nil).Connect(t.Context(), b, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := offered(t, c)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s: %q", client, got)
			}
			if text := c.InitializeResult().Instructions; strings.Contains(text, "remote_") || strings.Contains(text, "After start") || !strings.Contains(text, "send_message") || !strings.Contains(text, "wiki_search") {
				t.Error(text)
			}
			server.SetTools(func(n agenttools.Name) bool { return n != agenttools.WikiWrite })
			got = offered(t, c)
			slices.Sort(got)
			if !slices.Equal(got, want[:4]) {
				t.Errorf("%s: %q", client, got)
			}
			// Messages are off until the user turns them on.
			server.SetTools(agenttools.Choices(nil).On)
			got = offered(t, c)
			slices.Sort(got)
			if !slices.Equal(got, want[2:]) {
				t.Errorf("%s: %q", client, got)
			}
			c.Close()
		}
	}
}

// A bot is no session: it gets no messages, and nothing that could open a terminal or start another program.
func TestBotOnlyHasTheWiki(t *testing.T) {
	t.Parallel()
	server := NewForBot("test", control.NewClient("x"), everyTool)
	a, b := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), a, nil); err != nil {
		t.Fatal(err)
	}
	c, err := mcp.NewClient(&mcp.Implementation{Name: "codex-mcp-client"}, nil).Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got := offered(t, c)
	slices.Sort(got)
	if want := []agenttools.Name{agenttools.WikiRead, agenttools.WikiSearch, agenttools.WikiWrite}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if text := c.InitializeResult().Instructions; strings.Contains(text, "send_message") || !strings.Contains(text, "wiki_search") {
		t.Error(text)
	}
}

func TestWikiOfABot(t *testing.T) {
	t.Parallel()
	h := newWikiHarness(t)
	projects := h.manager.Projects()
	blog := projects[slices.IndexFunc(projects, func(p session.Project) bool { return p.Name == "blog" })]
	h.bots[1<<30] = bot.Agent{Chat: "one", Name: "reviewer", Kind: session.Codex, Project: &blog}
	h.bots[1<<30+1] = bot.Agent{Chat: "two", Name: "helper", Kind: session.Claude}

	// The chat says which project it is, not the folder that the process is in.
	h.as(true, control.Caller{Child: true, Pids: []int{5, 1 << 30}, Folder: h.folder["shop"], Process: "a"})
	if child, isBot := h.client.Inside(t.Context(), []int{5, 1 << 30}); !child || !isBot {
		t.Error("the app does not know its bot", child, isBot)
	}
	if child, isBot := h.client.Inside(t.Context(), []int{5}); child || isBot {
		t.Error("the app takes another process for its own", child, isBot)
	}
	h.want(`^organization: Org of the blog\n`, "wiki_search", args{})
	done := h.later(`(?s)it is saved.*revision: 4`, "wiki_write", args{"page": h.page["blog"], "revision": 3, "body": "new"})
	if q := h.decide(true); q.Bot != "reviewer" || q.Session != "" || q.Organization != "Org of the blog" {
		t.Errorf("%+v", q)
	}
	<-done
	// Also if the user has turned them on, and it calls one that it was not offered.
	h.user.set(agenttools.Choices{agenttools.ListPeers: true, agenttools.SendMessage: true})
	for tool, a := range map[string]args{"send_message": {"to": "shop/main", "message": "x"}, "list_peers": {}} {
		if text, isErr := h.call(tool, a); !isErr || !strings.Contains(text, session.ErrNoMessages.Error()) {
			t.Errorf("%s: %s", tool, text)
		}
	}

	h.as(true, control.Caller{Child: true, Pids: []int{1<<30 + 1}, Folder: h.folder["shop"], Process: "b"})
	for tool, a := range map[string]args{"wiki_search": {}, "wiki_read": {"page": h.page["shop"]}, "wiki_write": {"title": "x", "body": "x"}} {
		if text, isErr := h.call(tool, a); !isErr || !strings.Contains(text, "works in no project") {
			t.Errorf("%s: %s", tool, text)
		}
	}
}

func TestWikiOfTheProject(t *testing.T) {
	t.Parallel()
	h := newWikiHarness(t)
	other := folder(t, "other")
	h.as(false, control.Caller{Folder: filepath.Join(h.folder["shop"], "internal"), Process: "a"})
	h.want(`(?s)^organization: Org of the shop\npages: 1\n\n`+h.page["shop"]+`\tDeploy$`, "wiki_search", args{})
	h.want(`^organization: Org of the shop\n\n`+h.page["shop"]+`\tDeploy\n\t.*of the shop`, "wiki_search", args{"query": "STEP"})
	h.want(`No page has all of these words`, "wiki_search", args{"query": "blog"})
	h.want(`(?s)page: Deploy\nid: `+h.page["shop"]+`\nrevision: 3\n.* by Rani\n\nof the shop\nstep one$`, "wiki_read", args{"page": h.page["shop"]})
	refused := func(tool string, a args, why string) {
		t.Helper()
		if text, isErr := h.call(tool, a); !isErr || !regexp.MustCompile(why).MatchString(text) {
			t.Errorf("%s %v: %s", tool, a, text)
		}
	}
	refused("wiki_read", args{"page": h.page["blog"]}, "no page with this ID")

	// In a session, the folder says nothing: the agent can go to any.
	i, err := h.manager.Start(session.StartOptions{Kind: session.Claude, Cwd: h.folder["blog"], Name: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if i, err = h.manager.WaitReady(t.Context(), i.Address()); err != nil {
		t.Fatal(err)
	}
	screen, err := h.manager.Screen(i.Address(), 0)
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`pid=(\d+) `).FindStringSubmatch(screen)
	if found == nil {
		t.Fatal(screen)
	}
	pid, _ := strconv.Atoi(found[1])
	h.as(true, control.Caller{Child: true, Pids: []int{1 << 30, pid}, Folder: h.folder["shop"], Process: "b"})
	h.want(`^organization: Org of the blog\n`, "wiki_search", args{})
	refused("wiki_read", args{"page": h.page["shop"]}, "no page with this ID")
	done := h.later(`(?s)it is saved.*revision: 4`, "wiki_write", args{"page": h.page["blog"], "revision": 3, "body": "new"})
	q := h.decide(true)
	<-done
	if q.Session != "blog/main" || q.Organization != "Org of the blog" || q.After != "new" {
		t.Errorf("%+v", q)
	}

	// One that is not found is not taken for one outside.
	h.as(true, control.Caller{Child: true, Pids: []int{1 << 30}, Folder: h.folder["shop"], Process: "c"})
	for tool, a := range map[string]args{"wiki_search": {}, "wiki_read": {"page": h.page["shop"]}, "wiki_write": {"title": "x", "body": "x"}} {
		refused(tool, a, "not one of the FoxTerm that runs now")
	}
	h.as(false, control.Caller{Folder: other, Process: "d"})
	for tool, a := range map[string]args{"wiki_search": {}, "wiki_read": {"page": h.page["shop"]}, "wiki_write": {"title": "x", "body": "x"}} {
		refused(tool, a, "belongs to no project")
	}
}

func TestWikiWrite(t *testing.T) {
	t.Parallel()
	h := newWikiHarness(t)
	h.as(false, control.Caller{Folder: h.folder["shop"], Process: "a"})
	id := h.page["shop"]
	var done chan struct{}
	write := func(want string, a args) { done = h.later(want, "wiki_write", a) }
	write(`^organization: Org of the shop\nThe user declined`, args{"page": id, "revision": 3, "edits": []args{{"old": "step one", "new": "step 1"}}})
	if q := h.decide(false); q.Before != "of the shop\nstep one" || q.After != "of the shop\nstep 1" || q.Session != "" || q.Agent != "test" {
		t.Errorf("%+v", q)
	}
	<-done
	write(`it is saved.\nid: `+id+`\nrevision: 4$`, args{"page": id, "revision": 3, "edits": []args{{"old": "step one", "new": "step 1"}}})
	h.decide(true)
	<-done
	write(`it is saved.\nid: [A-Z2-7]{26}\nrevision: 1$`, args{"title": "Rollback", "parent": id, "body": "# Back"})
	h.decide(true)
	<-done
	h.want(`(?s)pages: 2\n\n`+id+`\tDeploy\n[A-Z2-7]{26}\t  Rollback$`, "wiki_search", args{})
	h.want(`(?s)revision: 4\n.* by Rani, through test\n\nof the shop\nstep 1$`, "wiki_read", args{"page": id})

	// It ends with the process that has asked.
	write(`The agent is gone`, args{"title": "x", "body": "x"})
	for range 1000 {
		if list, _ := h.wiki.Questions(); len(list) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := h.client.LeaveWiki(t.Context()); err != nil {
		t.Error(err)
	}
	<-done
	if list, _ := h.wiki.Questions(); len(list) != 0 {
		t.Errorf("%+v", list)
	}
}

// The app decides, also for whoever calls it without the MCP server.
func TestWikiToolThatIsOff(t *testing.T) {
	t.Parallel()
	h := newWikiHarness(t)
	h.as(false, control.Caller{Folder: h.folder["shop"], Process: "a"})
	calls := map[agenttools.Name]args{agenttools.WikiSearch: {}, agenttools.WikiRead: {"page": h.page["shop"]}, agenttools.WikiWrite: {"title": "x", "body": "x"}}
	for off := range calls {
		h.user.set(agenttools.Choices{off: false})
		if text, isErr := h.call(string(off), calls[off]); !isErr || !strings.Contains(text, "turned off the tool "+string(off)+" ") {
			t.Errorf("%s: %s", off, text)
		}
		op := strings.ReplaceAll(string(off), "_", "-")
		_, out := post(t, h.address, op, []byte(`{"wiki":{"caller":{"folder":`+quoted(h.folder["shop"])+`},"page":"`+h.page["shop"]+`","write":{"title":"x","body":"x"}}}`))
		if !strings.Contains(string(out), "turned off the tool") || strings.Contains(string(out), "step one") {
			t.Errorf("%s: %s", op, out)
		}
	}
	h.user.set(nil)
	h.locked.Store(true)
	for tool, a := range calls {
		if text, isErr := h.call(string(tool), a); !isErr || !strings.Contains(text, "FoxTerm is locked") {
			t.Errorf("%s: %s", tool, text)
		}
	}
}

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }
