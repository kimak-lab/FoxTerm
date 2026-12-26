package main

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/browser"
	"foxterm/internal/files"
	"foxterm/internal/session"
)

// browserData returns the data folder of an instance that keeps everything in a temporary folder.
func browserData(t *testing.T) string {
	base := t.TempDir()
	// What os.UserCacheDir reads on Windows.
	t.Setenv("LocalAppData", filepath.Join(base, "local"))
	return filepath.Join(base, "foxterm-test")
}

func TestBrowserFolder(t *testing.T) {
	data := browserData(t)
	got, err := browserFolder(data)
	want := filepath.Join(data, "browser")
	if runtime.GOOS == "windows" {
		// Not in the data folder, which can travel to other computers.
		want = filepath.Join(os.Getenv("LocalAppData"), "foxterm-test", "browser")
	}
	if err != nil || got != want {
		t.Errorf("%q %v, want %q", got, err, want)
	}
}

func TestBrowserService(t *testing.T) {
	s := newBrowserService(browserData(t))
	list, err := s.Profiles()
	if err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
	work, err := s.Create(" <b>Work</b> ")
	if err != nil {
		t.Fatal(err)
	}
	if work.Name != "<b>Work</b>" || work.CanAllowAgents() {
		t.Errorf("%+v", work)
	}
	if _, err := s.Create(""); err == nil {
		t.Error("a profile without a name")
	}
	if err := s.Rename(work.ID, "Play"); err != nil {
		t.Fatal(err)
	}
	// The same folder, as after a restart.
	again := &BrowserService{folder: s.folder}
	list, err = again.Profiles()
	if err != nil || len(list) != 1 || list[0].Name != "Play" {
		t.Fatalf("%v %v", list, err)
	}
	if warning, err := s.Delete(work.ID); err != nil || warning != "" {
		t.Fatalf("%q %v", warning, err)
	}
	if list, err = s.Profiles(); err != nil || len(list) != 0 {
		t.Errorf("%v %v", list, err)
	}
	if _, err := s.Delete(work.ID); err == nil {
		t.Error("deleted twice")
	}
}

func TestBrowserServiceKeepsACorruptList(t *testing.T) {
	s := newBrowserService(browserData(t))
	path := filepath.Join(s.folder, "profiles.json")
	if err := os.MkdirAll(s.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a list"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.Profiles(); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Errorf("%v", err)
		}
		if _, err := s.Create("Work"); err == nil {
			t.Error("a new list over a corrupt one")
		}
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "not a list" {
		t.Errorf("%q %v", body, err)
	}
	// Once the user has repaired it, it works without a restart.
	if err := os.WriteFile(path, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("Work"); err != nil {
		t.Error(err)
	}
}

func TestFilesPanelDoesNotShowTheProfiles(t *testing.T) {
	data := browserData(t)
	s := newBrowserService(data)
	if _, err := s.Create("Work"); err != nil {
		t.Fatal(err)
	}
	// A project that has the profiles in it, such as the home folder.
	project := filepath.Dir(s.folder)
	if _, err := files.List(project, "browser"); !errors.Is(err, files.ErrHidden) {
		t.Errorf("the folder is listed: %v", err)
	}
	if _, err := files.Read(project, "browser/profiles.json", true); !errors.Is(err, files.ErrHidden) {
		t.Errorf("the list is read: %v", err)
	}
}

func TestCheckChosenBrowser(t *testing.T) {
	s := &BrowserService{}
	if err := s.Check(""); err != nil {
		t.Error(err)
	}
	if err := s.Check(filepath.Join(t.TempDir(), "gone.exe")); err == nil {
		t.Error("a browser that is gone")
	}
}

func TestOpenPage(t *testing.T) {
	s := newBrowserService(browserData(t))
	var opened []string
	s.openDefault = func(address string) error {
		opened = append(opened, address)
		return nil
	}
	asked := 0
	s.selected = func() (browser.Browser, error) {
		asked++
		return browser.Browser{}, browser.ErrNone
	}
	work, err := s.Create("Work")
	if err != nil {
		t.Fatal(err)
	}

	for _, address := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "data:text/html,x", "chrome://settings", "--headless", "example.com"} {
		if err := s.Open(work.ID, address); err == nil {
			t.Errorf("%q was opened", address)
		}
		if err := s.OpenInDefault(address); err == nil {
			t.Errorf("%q was opened in the default browser", address)
		}
	}
	if asked != 0 || len(opened) != 0 {
		t.Errorf("%d %q", asked, opened)
	}

	// Without a browser, a profile cannot be opened, but the default browser can.
	if err := s.Open(work.ID, "http://localhost:5173"); !errors.Is(err, browser.ErrNone) {
		t.Errorf("%v", err)
	}
	if err := s.OpenProfile(work.ID); !errors.Is(err, browser.ErrNone) {
		t.Errorf("%v", err)
	}
	if err := s.OpenInDefault(" localhost:5173 "); err != nil || len(opened) != 1 || opened[0] != "http://localhost:5173" {
		t.Errorf("%q %v", opened, err)
	}

	// The browser is asked for again each time.
	s.selected = func() (browser.Browser, error) {
		return browser.Browser{Name: "Gone", Path: filepath.Join(t.TempDir(), "gone.exe")}, nil
	}
	if got, err := s.Selected(); err != nil || got.Name != "Gone" {
		t.Errorf("%v %v", got, err)
	}
	if err := s.Open(work.ID, "http://localhost:5173"); err == nil || !strings.Contains(err.Error(), "Cannot start Gone") {
		t.Errorf("%v", err)
	}
}

func TestBrowserServiceAgentAccess(t *testing.T) {
	s := newBrowserService(browserData(t))
	projects := []session.Project{{ID: "a", Name: "shop", Path: t.TempDir()}, {ID: "b", Name: "blog", Path: t.TempDir()}}
	s.projects = func() []session.Project { return projects }
	mine, err := s.Create("Mine")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := s.CreateForAgents("Agent")
	if err != nil || !agent.CanAllowAgents() {
		t.Fatalf("%+v %v", agent, err)
	}
	// access returns what the page is told about the agent profile.
	access := func() ProfileAccess {
		t.Helper()
		got, err := s.AgentAccess()
		if err != nil || got.Warning != "" {
			t.Fatalf("%q %v", got.Warning, err)
		}
		// Only profiles that can be allowed are in it.
		if _, ok := got.Profiles[mine.ID]; ok || len(got.Profiles) != 1 {
			t.Fatalf("%+v", got.Profiles)
		}
		return got.Profiles[agent.ID]
	}
	allowed := func(a ProfileAccess) (ids []string) {
		for _, p := range a.Projects {
			if p.Allowed {
				ids = append(ids, p.ID)
			}
		}
		return ids
	}
	// A new profile allows nothing.
	if a := access(); a.All || len(a.Projects) != 2 || allowed(a) != nil {
		t.Errorf("%+v", a)
	}
	shop := browser.AllowedProject{ID: "a", Path: projects[0].Path}
	if err := s.SetAgentAccess(mine.ID, browser.Access{Projects: []browser.AllowedProject{shop}}); err == nil {
		t.Error("a personal profile was allowed")
	}
	if err := s.SetAgentAccess(agent.ID, browser.Access{Projects: []browser.AllowedProject{shop}}); err != nil {
		t.Fatal(err)
	}
	if a := access(); !slices.Equal(allowed(a), []string{"a"}) || a.Projects[0].Changed || a.Projects[1].Changed {
		t.Errorf("%+v", a)
	}
	projects[0].Path = t.TempDir()
	if a := access(); allowed(a) != nil || !a.Projects[0].Changed || a.Projects[1].Changed {
		t.Errorf("%+v", a)
	}
	if err := s.SetAgentAccess(agent.ID, browser.Access{Projects: []browser.AllowedProject{shop}}); err == nil {
		t.Error("allowed in a folder that the user did not see")
	}
	if err := s.SetAgentAccess(agent.ID, browser.Access{All: true}); err != nil {
		t.Fatal(err)
	}
	if a := access(); !a.All || !slices.Equal(allowed(a), []string{"a", "b"}) {
		t.Errorf("%+v", a)
	}
	if err := s.SetAgentAccess(agent.ID, browser.Access{}); err != nil {
		t.Fatal(err)
	}
	if a := access(); a.All || allowed(a) != nil {
		t.Errorf("%+v", a)
	}
	// Deleting the profile forgets who could use it.
	if err := s.SetAgentAccess(agent.ID, browser.Access{All: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(agent.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AgentAccess(); err != nil || len(got.Profiles) != 0 {
		t.Errorf("%+v %v", got, err)
	}
	if !s.grants.Access(agent.ID).None() {
		t.Error("the deleted profile is still allowed")
	}
}

func TestSessionBrowser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Node.js of the test is a shell script")
	}
	s := newBrowserService(browserData(t))
	bin := t.TempDir()
	node := filepath.Join(bin, "node")
	if err := os.WriteFile(node, []byte("#!/bin/sh\necho v24.1.0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.env = []string{"PATH=" + bin, "HOME=" + t.TempDir()}
	projects := []session.Project{{ID: "a", Name: "shop", Path: t.TempDir()}, {ID: "b", Name: "blog", Path: t.TempDir()}}
	s.projects = func() []session.Project { return projects }
	info := func(n int) session.Info {
		return session.Info{ID: "terminal-" + projects[n].ID, ProjectID: projects[n].ID, Project: projects[n].Name, Name: "claude", Kind: session.Claude, Cwd: projects[n].Path}
	}
	// none checks that a session gets nothing, not even a reason.
	none := func(what string, i session.Info) {
		t.Helper()
		if got, err := s.sessionBrowser(i); got != nil || err != nil {
			t.Errorf("%s: %+v %v", what, got, err)
		}
	}

	all, err := s.CreateForAgents("Everything")
	if err != nil {
		t.Fatal(err)
	}
	none("before the user allows it", info(0))
	if err := s.SetAgentAccess(all.ID, browser.Access{All: true}); err != nil {
		t.Fatal(err)
	}

	// Allowed, a session is told what is missing until it is there.
	if got, err := s.sessionBrowser(info(0)); got != nil || !errors.Is(err, browser.ErrNoTools) {
		t.Errorf("%+v %v", got, err)
	}
	script := filepath.Join(s.folder, "tools", browser.MCPVersion, "node_modules", "chrome-devtools-mcp", "out", "Default", "gen", "src", "bin", "chrome-devtools-mcp.js")
	for path, body := range map[string]string{
		script: "",
		filepath.Join(s.folder, "tools", browser.MCPVersion, "node_modules", "chrome-devtools-mcp", "package.json"): `{"name":"chrome-devtools-mcp","version":"` + browser.MCPVersion + `"}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if tools, err := s.AgentTools(); err != nil || !tools.Installed || tools.Node != "24.1.0" || tools.NodeProblem != "" || tools.Version != browser.MCPVersion {
		t.Errorf("%+v %v", tools, err)
	}

	server, err := s.sessionBrowser(info(0))
	if err != nil || server == nil {
		t.Fatal(server, err)
	}
	config := filepath.Join(server.Folder, "mcp-config.json")
	// The tools only run behind the guard of FoxTerm, never on their own.
	temp := filepath.Join(server.Folder, "tmp")
	if server.Name != "foxterm-browser" || server.Command != s.self || !filepath.IsAbs(s.self) ||
		!slices.Equal(server.Args, []string{"browser-tools", temp, node, script, "--config=" + config}) ||
		server.Env["TMPDIR"] != filepath.Join(server.Folder, "tmp") || !strings.HasPrefix(server.Folder, filepath.Join(s.folder, "agents")) ||
		!slices.Equal(server.Tools, browser.ToolNames()) || !slices.Contains(server.Tools, "take_snapshot") {
		t.Errorf("%+v", server)
	}
	body, err := os.ReadFile(config)
	if err != nil || !strings.Contains(string(body), `"wsEndpoint": "ws://127.0.0.1:`) {
		t.Errorf("%s %v", body, err)
	}
	// The token is only in that file.
	if _, token, ok := strings.Cut(string(body), `Bearer `); !ok || strings.Contains(strings.Join(server.Args, " "), strings.Split(token, `\"`)[0]) {
		t.Error("the token is in the arguments")
	}
	// The page is told the terminal, which keeps its ID when it is renamed.
	if ids := slices.Collect(maps.Values(s.terminals)); !slices.Equal(ids, []string{"terminal-a"}) {
		t.Error(ids)
	}
	// Nothing is in use until the agent connects.
	if uses := s.Uses(); uses == nil || len(uses) != 0 {
		t.Error(uses)
	}
	// Stop takes the token away, not the grant, and leaves the reason for the guard of the tools.
	profile, _ := s.profileFor(info(0))
	s.Stop(profile)
	if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
		t.Error("the token is left", err)
	}
	if why, err := os.ReadFile(filepath.Join(server.Folder, "stopped")); err != nil || !strings.Contains(string(why), "stopped") {
		t.Errorf("%q %v", why, err)
	}
	if got, ok := s.profileFor(info(0)); !ok || got != profile {
		t.Error("the grant is gone")
	}
	server.Close()
	if _, err := os.Stat(server.Folder); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder of the session is left: %v", err)
	}
	if len(s.terminals) != 0 {
		t.Error(s.terminals)
	}

	// Sessions that are never given one, also with every project allowed.
	delegated := info(0)
	delegated.Origin = &session.Origin{Device: "d", Name: "laptop"}
	none("opened by an agent on another computer", delegated)
	shell := info(0)
	shell.Kind = session.Shell
	none("a shell", shell)
	outside := info(0)
	outside.Cwd = t.TempDir()
	none("outside of the folder of the project", outside)

	// A profile that is made for a project is used in it, although an older one is allowed everywhere.
	own, err := s.CreateForAgents("Shop only")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAgentAccess(own.ID, browser.Access{Projects: []browser.AllowedProject{{ID: "a", Path: projects[0].Path}}}); err != nil {
		t.Fatal(err)
	}
	for n, want := range []string{own.ID, all.ID} {
		if got, ok := s.profileFor(info(n)); !ok || got != want {
			t.Errorf("%s gets %s", projects[n].Name, got)
		}
	}

	s.tools = browser.NewMCP(filepath.Join(s.folder, "tools"), []string{"PATH=" + t.TempDir(), "HOME=" + t.TempDir()}, nil)
	if _, err := s.tools.Node(); err != nil { // a computer can have one in /usr/bin
		if got, err := s.sessionBrowser(info(0)); got != nil || err == nil || !strings.Contains(err.Error(), "Node.js") {
			t.Errorf("without Node.js: %+v %v", got, err)
		}
	}

	for _, id := range []string{own.ID, all.ID} {
		if err := s.SetAgentAccess(id, browser.Access{}); err != nil {
			t.Fatal(err)
		}
	}
	none("after the user took it back", info(0))
}

// The methods of the service are what the page can call, so none may hand out what gives a browser to
// an agent.
func TestBrowserServiceHandsOutNoGrant(t *testing.T) {
	secret := []reflect.Type{
		reflect.TypeFor[browser.Grant](), reflect.TypeFor[browser.Grants](),
		reflect.TypeFor[browser.Bridge](), reflect.TypeFor[browser.Session](),
	}
	seen := map[reflect.Type]bool{}
	var check func(method string, of reflect.Type)
	check = func(method string, of reflect.Type) {
		if slices.Contains(secret, of) {
			t.Errorf("%s hands out %s", method, of)
		}
		if seen[of] {
			return
		}
		seen[of] = true
		switch of.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map, reflect.Chan:
			check(method, of.Elem())
		case reflect.Struct:
			for i := range of.NumField() {
				if f := of.Field(i); f.IsExported() {
					check(method, f.Type)
				}
			}
		}
	}
	service := reflect.TypeFor[*BrowserService]()
	for i := range service.NumMethod() {
		method := service.Method(i)
		for j := range method.Type.NumOut() {
			check(method.Name, method.Type.Out(j))
		}
	}
}

func TestBannedSites(t *testing.T) {
	data := browserData(t)
	s := newBrowserService(data)
	s.projects = func() []session.Project { return nil }
	wantSites := func(s *BrowserService, sites ...string) {
		t.Helper()
		if got, err := s.BannedSites(); err != nil || got.Lost || got.Sites == nil || !slices.Equal(got.Sites, sites) {
			t.Errorf("%+v %v", got, err)
		}
	}
	// Agents can open everything until the user says otherwise.
	wantSites(s)
	if got, err := s.BanSite("https://Example.com/x"); got != "example.com" || err != nil {
		t.Error(got, err)
	}
	if _, err := s.BanSite("not a site"); err == nil {
		t.Error("accepted")
	}
	if _, err := s.BanSite("192.168.1.1"); err != nil {
		t.Error(err)
	}
	wantSites(s, "192.168.1.1", "example.com")
	again := newBrowserService(data)
	wantSites(again, "192.168.1.1", "example.com")
	if err := again.UnbanSite("example.com"); err != nil {
		t.Error(err)
	}
	wantSites(again, "192.168.1.1")
	// Without a lost list, there is nothing to start anew.
	if err := again.ResetBannedSites(); err != nil {
		t.Error(err)
	}
	wantSites(again, "192.168.1.1")
}

// The user can open pages with Edge, agents cannot use it.
func TestAgentBrowser(t *testing.T) {
	s := &BrowserService{}
	for program, refused := range map[string]bool{"chrome.exe": false, "brave.exe": false, "msedge.exe": true} {
		s.selected = func() (browser.Browser, error) {
			return browser.Browser{Path: filepath.Join("somewhere", program)}, nil
		}
		if _, err := s.agentBrowser(); (err != nil) != refused {
			t.Errorf("%s: %v", program, err)
		}
	}
	s.selected = func() (browser.Browser, error) { return browser.Browser{}, browser.ErrNone }
	if _, err := s.agentBrowser(); !errors.Is(err, browser.ErrNone) {
		t.Error(err)
	}
}
