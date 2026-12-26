package browser

import (
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

func TestParseSite(t *testing.T) {
	for input, want := range map[string]string{
		"example.com":                          "example.com",
		"  Example.COM.  ":                     "example.com",
		"*.example.com":                        "example.com",
		"https://www.example.com/path?q=1#x":   "www.example.com",
		"http://localhost@example.com/":        "example.com",
		"example.com:8080":                     "example.com",
		"example.com/":                         "example.com",
		"localhost.example.com":                "localhost.example.com",
		"ex%41mple.com":                        "example.com",
		"ｅｘａｍｐｌｅ。ｃｏｍ":                          "example.com",
		"BÜCHER.example":                       "xn--bcher-kva.example",
		"faß.de":                               "xn--fa-hia.de",
		"localhost":                            "localhost",
		"127.1":                                "127.0.0.1",
		"2130706433":                           "127.0.0.1",
		"0x7F.0.0.1":                           "127.0.0.1",
		"0300.0250.1.1":                        "192.168.1.1",
		"192.168.1.1.":                         "192.168.1.1",
		"http://192.168.1.1:3000/":             "192.168.1.1",
		"::1":                                  "::1",
		"[::1]:3000":                           "::1",
		"https://[2001:DB8:0:0:0:0:0:1]:443/x": "2001:db8::1",
		"::ffff:192.168.1.1":                   "192.168.1.1",
		"my_host":                              "my_host",
	} {
		if got, err := ParseSite(input); got != want || err != nil {
			t.Errorf("%q: %q, %v, want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", " ", "*", "*.", "exa mple.com", "example..com", ".example.com", "a*.example.com", "example.*",
		"999.999.999.999", "1.2.3.4.5", "08", "[example.com]", "[127.0.0.1]", "[::1", "fe80::1%eth0", "example.com:x", "example.com:70000",
		"%zz.example.com", checkDomain, "a." + checkDomain, strings.Repeat("a", 64) + ".com", `a".com`, "a\n.com"} {
		if got, err := ParseSite(input); err == nil {
			t.Errorf("%q: %q was accepted", input, got)
		}
	}
}

// madeComputer is a made-up one, which localhost stands for.
func madeComputer() ([]string, []netip.Addr) {
	return []string{"mypc", "mypc.local"}, []netip.Addr{netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("fd00::5")}
}

// cases are what a list of banned.test, xn--bcher-kva.test, 192.0.2.1, 2001:db8::1 and, with local,
// localhost refuses. The hosts are written as a browser gives them to a script.
var cases = []struct {
	host           string
	listed, local_ bool // refused without and with localhost on the list
}{
	{"banned.test", true, true}, {"banned.test.", true, true}, {"a.b.banned.test", true, true}, {"xn--bcher-kva.test", true, true},
	{"192.0.2.1", true, true}, {"2001:db8::1", true, true}, {"::ffff:c000:201", true, true}, {"x." + checkDomain, true, true},
	{"notbanned.test", false, false}, {"banned.test.other.test", false, false}, {"banned.testing.test", false, false}, {"test", false, false},
	{"192.0.2.10", false, false}, {"2001:db8::2", false, false}, {"bucher.test", false, false}, {"localhost.example.com", false, false},
	{"example.localhost.com", false, false}, {"128.0.0.1", false, false}, {"127.example.com", false, false}, {"10.0.0.1", false, false},
	{"localhost", false, true}, {"localhost.", false, true}, {"a.localhost", false, true}, {"127.0.0.1", false, true}, {"127.8.9.10", false, true},
	{"::1", false, true}, {"0.0.0.0", false, true}, {"::", false, true}, {"::ffff:7f00:1", false, true}, {"loopback", false, true},
	{"ip6-localhost", false, true}, {"mypc", false, true}, {"mypc.local", false, true}, {"192.168.1.5", false, true}, {"fd00::5", false, true},
	{"192.168.1.6", false, false}, {"otherpc", false, false},
}

var listed = []string{"banned.test", "xn--bcher-kva.test", "192.0.2.1", "2001:db8::1"}

func TestBanListRefuses(t *testing.T) {
	without := newBanList(listed, false, madeComputer)
	with := newBanList(append(slices.Clone(listed), "localhost"), false, madeComputer)
	lost := newBanList(nil, true, madeComputer)
	for _, c := range cases {
		host := c.host
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		for _, address := range []string{"http://" + host + "/", "https://user@" + host + ":8443/a?b#c"} {
			u, err := url.Parse(address)
			if err != nil {
				t.Fatal(address, err)
			}
			if got := without.Refuses(u); got != c.listed {
				t.Errorf("%s: refused %v", address, got)
			}
			if got := with.Refuses(u); got != c.local_ {
				t.Errorf("%s with localhost: refused %v", address, got)
			}
			if !lost.Refuses(u) {
				t.Errorf("%s: a lost list lets it through", address)
			}
		}
	}
	// localhost before an @ or before another domain is not this computer.
	for _, address := range []string{"http://localhost@example.com/", "http://127.0.0.1@example.com/", "http://localhost.example.com/"} {
		if !(gate{sites: with}).pageAllowed(address) {
			t.Errorf("%s is refused with localhost on the list", address)
		}
	}
	// Spellings that the browser rewrites.
	for _, address := range []string{"http://BANNED.test/", "http://%62anned.test/", "http://ｂａｎｎｅｄ。ｔｅｓｔ/", "http://bücher.test/", "http://BÜCHER.test/",
		"http://3221225985/", "http://0xc0.0.2.1/", "http://192.0.513/", "http://[::ffff:192.0.2.1]/", "http://[2001:0DB8::0001]/"} {
		g := gate{sites: without}
		if g.pageAllowed(address) {
			t.Errorf("%s is allowed", address)
		}
	}
	// What cannot be read is refused, and what only a browser can read after the host does not matter.
	g := gate{sites: without}
	for address, want := range map[string]bool{
		"http:banned.test": false, "http:////banned.test/": false, "http://banned.test\\@other.test/": false, "http:///x": false,
		"http://[fe80::1%25eth0]/": false, "http://999.999.999.999/": false,
		"https://other.test/100%": true, "https://other.test/a%zz?b=%": true, "https://other.test\\x": true, "https://other.test?u=https://banned.test/": true,
		"https://other.test#@banned.test": true,
	} {
		if got := g.pageAllowed(address); got != want {
			t.Errorf("%s: allowed %v", address, got)
		}
	}
}

// The script that the browser runs refuses the same hosts as the filter.
func TestBanListScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js runs the script here")
	}
	lists := map[string]*banList{
		"listed": newBanList(listed, false, madeComputer),
		"local":  newBanList(append(slices.Clone(listed), "127.0.0.1"), false, madeComputer),
		"lost":   newBanList(nil, true, madeComputer),
	}
	for name, list := range lists {
		var hosts []string
		var want []bool
		for _, c := range cases {
			// A browser gives the host in lower case, and as it is otherwise.
			hosts = append(hosts, c.host)
			want = append(want, map[string]bool{"listed": c.listed, "local": c.local_, "lost": true}[name])
		}
		data, _ := json.Marshal(hosts)
		script := filepath.Join(t.TempDir(), "script.js")
		write(t, script, list.script("127.0.0.1:9")+"console.log(JSON.stringify("+string(data)+`.map((h) => FindProxyForURL("http://x/", h))))`)
		out, err := exec.Command(node, script).Output()
		var got []string
		if err != nil || json.Unmarshal(out, &got) != nil || len(got) != len(hosts) {
			t.Fatal(name, err, string(out))
		}
		for i, host := range hosts {
			if refused := got[i] == "PROXY 127.0.0.1:9"; refused != want[i] || !refused && got[i] != "DIRECT" {
				t.Errorf("%s: %s: %s", name, host, got[i])
			}
		}
	}
}

// A browser asks its script about every host but localhost and link-local addresses, which rules for
// resolving names refuse.
func TestBanListArguments(t *testing.T) {
	arguments := func(sites ...string) (rules, script string) {
		for _, option := range newBanList(sites, false, madeComputer).Arguments("127.0.0.1:1234") {
			if value, ok := strings.CutPrefix(option, "--host-resolver-rules="); ok {
				rules = value
			}
			if value, ok := strings.CutPrefix(option, "--proxy-pac-url=data:application/x-ns-proxy-autoconfig;base64,"); ok {
				data, err := base64.StdEncoding.DecodeString(value)
				if err != nil {
					t.Fatal(err)
				}
				script = string(data)
			}
		}
		if options := newBanList(sites, false, madeComputer).Arguments("127.0.0.1:1234"); !slices.Contains(options, "--webrtc-ip-handling-policy=disable_non_proxied_udp") {
			t.Error("WebRTC could use UDP", options)
		}
		return rules, script
	}
	if rules, script := arguments("example.com", "192.168.1.1"); rules != "" || !strings.Contains(script, `"PROXY 127.0.0.1:1234"`) {
		t.Error(rules, script)
	}
	rules, script := arguments("localhost")
	for _, want := range []string{"MAP foxterm-refuse.invalid 127.0.0.1, ", "MAP localhost ~NOTFOUND", "MAP *.localhost ~NOTFOUND", "MAP 127.* ~NOTFOUND",
		"MAP ::1 ~NOTFOUND", "MAP 0.0.0.0 ~NOTFOUND", "MAP :: ~NOTFOUND", "MAP ::ffff:7f* ~NOTFOUND"} {
		if !strings.Contains(rules, want) {
			t.Errorf("no %q in %s", want, rules)
		}
	}
	// The rules could keep the browser from the address of the bridge.
	if !strings.Contains(script, `"PROXY foxterm-refuse.invalid:1234"`) {
		t.Error(script)
	}
	if rules, _ := arguments("169.254.1.1", "fe80::1", "dev.localhost"); !strings.Contains(rules, "MAP 169.254.1.1 ~NOTFOUND") ||
		!strings.Contains(rules, "MAP ::ffff:a9fe:101 ~NOTFOUND") || !strings.Contains(rules, "MAP fe80::1 ~NOTFOUND") || !strings.Contains(rules, "MAP dev.localhost ~NOTFOUND") || strings.Contains(rules, "MAP localhost ") {
		t.Error(rules)
	}
}

func TestThisComputer(t *testing.T) {
	names, addresses := thisComputer()
	for _, a := range addresses {
		if a.IsLoopback() || a.IsLinkLocalUnicast() {
			t.Error(a)
		}
	}
	if host, err := os.Hostname(); err == nil && len(names) == 0 {
		t.Error("no name for", host)
	}
}

func wantBanned(t *testing.T, g *Grants, lost bool, sites ...string) {
	t.Helper()
	got, gotLost := g.Banned()
	if gotLost != lost || !slices.Equal(got, sites) {
		t.Errorf("got %q, lost %v", got, gotLost)
	}
}

func ban(t *testing.T, g *Grants, input string) {
	t.Helper()
	if _, err := g.Ban(input); err != nil {
		t.Fatal(err)
	}
}

func TestBannedSitesStay(t *testing.T) {
	folder, p := newProfiles(t)
	c := newProjects(t)
	g := OpenGrants(p, c.folder)
	wantBanned(t, g, false)
	if g.Sites() != nil {
		t.Error("an empty list is one")
	}
	agent := create(t, p, "Agent", browser.ForAgents)
	allow(t, g, agent.ID, c.chosen("shop"))
	ban(t, g, "https://B.test/x")
	ban(t, g, "a.test")
	ban(t, g, "b.test.")
	// A change of the grants keeps the list, and the other way round.
	allow(t, g, agent.ID, c.chosen("shop", "blog"))
	g = OpenGrants(open(t, folder), c.folder)
	wantBanned(t, g, false, "a.test", "b.test")
	wantAccess(t, g, agent.ID, c.session("blog"), true)
	if s := g.Sites(); s == nil || !s.Refuses(&url.URL{Scheme: "https", Host: "www.a.test"}) || s.Refuses(&url.URL{Scheme: "https", Host: "c.test"}) {
		t.Errorf("%+v", s)
	}
	if _, err := g.Ban("no site"); err == nil {
		t.Error("accepted")
	}
	if err := g.Unban("a.test"); err != nil {
		t.Fatal(err)
	}
	if err := g.Unban("never.test"); err != nil {
		t.Fatal(err)
	}
	g = OpenGrants(open(t, folder), c.folder)
	wantBanned(t, g, false, "b.test")
	wantAccess(t, g, agent.ID, c.session("blog"), true)
	// The list is not for ever long.
	var long []string
	for i := range maxSites {
		long = append(long, "s"+strings.Repeat("x", i%7)+".test"+string(rune('a'+i%26))+string(rune('a'+i/26%26)))
	}
	g.banned = long
	if _, err := g.Ban("one-more.test"); err != errSitesFull {
		t.Error(err)
	}
}

// Taking entries away would let agents open more, so a list that was damaged, or that something else
// wrote, refuses everything until the user starts a new one.
func TestBannedSitesThatAreDamaged(t *testing.T) {
	for name, damage := range map[string]func(file, key string){
		"an entry removed": func(file, _ string) {
			body, _ := os.ReadFile(file)
			var disk map[string]any
			if err := json.Unmarshal(body, &disk); err != nil {
				panic(err)
			}
			disk["banned"] = []string{"b.test"}
			body, _ = json.Marshal(disk)
			os.WriteFile(file, body, 0o600)
		},
		"the list removed": func(file, _ string) {
			body, _ := os.ReadFile(file)
			var disk map[string]any
			json.Unmarshal(body, &disk)
			delete(disk, "banned")
			body, _ = json.Marshal(disk)
			os.WriteFile(file, body, 0o600)
		},
		"written by another": func(file, _ string) { os.WriteFile(file, []byte(`{"profiles":{}}`), 0o600) },
		"cut off":            func(file, _ string) { os.WriteFile(file, []byte(`{"pro`), 0o600) },
		"the file deleted":   func(file, _ string) { os.Remove(file) },
		"the key deleted":    func(_, key string) { os.Remove(key) },
	} {
		t.Run(name, func(t *testing.T) {
			folder, p := newProfiles(t)
			c := newProjects(t)
			g := OpenGrants(p, c.folder)
			ban(t, g, "a.test")
			ban(t, g, "b.test")
			damage(filepath.Join(folder, grantsFile), filepath.Join(folder, grantsKeyFile))
			g = OpenGrants(open(t, folder), c.folder)
			anything := &url.URL{Scheme: "https", Host: "anything.test"}
			wantBanned(t, g, true)
			if s := g.Sites(); s == nil || !s.Refuses(anything) {
				t.Fatal("not everything is refused")
			}
			// Allowing a project again, or adding a site, does not make the old list known.
			agent := create(t, g.profiles, "Agent", browser.ForAgents)
			allow(t, g, agent.ID, c.chosen("shop"))
			ban(t, g, "c.test")
			g = OpenGrants(open(t, folder), c.folder)
			wantBanned(t, g, true, "c.test")
			if !g.Sites().Refuses(anything) {
				t.Error("not everything is refused after a change")
			}
			if err := g.ResetBanned(); err != nil {
				t.Fatal(err)
			}
			g = OpenGrants(open(t, folder), c.folder)
			wantBanned(t, g, false)
			wantAccess(t, g, agent.ID, c.session("shop"), true)
		})
	}
}

// Adding a site holds although it cannot be saved, and taking one away does not.
func TestBannedSitesWithoutSaving(t *testing.T) {
	folder, p := newProfiles(t)
	c := newProjects(t)
	g := OpenGrants(p, c.folder)
	ban(t, g, "a.test")
	// The list cannot be written in the place of a folder.
	if err := os.Remove(filepath.Join(folder, grantsFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(folder, grantsFile, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if site, err := g.Ban("b.test"); site != "b.test" || err == nil {
		t.Error(site, err)
	}
	wantBanned(t, g, false, "a.test", "b.test")
	if err := g.Unban("a.test"); err == nil {
		t.Error("saved")
	}
	wantBanned(t, g, false, "a.test", "b.test")
	if again := OpenGrants(open(t, folder), c.folder); again.Sites() == nil {
		t.Error("everything can be opened after a restart")
	}
}

// The bridge starts a browser with the list, and only gives it to an agent if it uses it.
func TestBridgeWithBannedSites(t *testing.T) {
	f := newFake(t)
	f.sites = newBanList([]string{"banned.test"}, false, madeComputer)
	profile := filepath.Join(f.folder, "profiles", f.profile.ID)
	worker := filepath.Join(profile, "Default", "Service Worker", "Database")
	cookies := filepath.Join(profile, "Default", "Cookies")
	if err := os.MkdirAll(worker, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, cookies, "logins")
	s := f.open("shop/api")
	a := dial(t, s)
	if failed := failure(a.call("Page.navigate", `{"url":"about:blank"}`, a.attach())); failed != "" {
		t.Fatal(failed)
	}
	for _, want := range []string{"--proxy-pac-url=data:", "Network.clearBrowserCache", "." + checkDomain, `"method":"Target.closeTarget"`} {
		if !strings.Contains(f.received(), want) {
			t.Errorf("no %s", want)
		}
	}
	if _, err := os.Stat(filepath.Dir(worker)); !os.IsNotExist(err) {
		t.Error("the service workers are still there:", err)
	}
	if _, err := os.Stat(cookies); err != nil {
		t.Error("the logins are gone:", err)
	}
	// The command of an agent says it too.
	page := a.attach()
	if failed := failure(a.call("Page.navigate", `{"url":"https://www.banned.test/"}`, page)); failed != errSite.Error() {
		t.Errorf("got %q", failed)
	}

	// A new list closes the browser, and the next connection gets one with it.
	before := strings.Count(f.received(), `"args":`)
	f.sites = newBanList([]string{"other.test"}, false, madeComputer)
	f.bridge.CloseBrowsers()
	if !a.closed(10 * time.Second) {
		t.Error("the agent was not cut off")
	}
	a = dial(t, s)
	if failed := failure(a.call("Page.navigate", `{"url":"https://other.test/"}`, a.attach())); failed != errSite.Error() {
		t.Errorf("got %q", failed)
	}
	if got := strings.Count(f.received(), `"args":`); got != before+1 {
		t.Errorf("%d browsers, then %d", before, got)
	}
}

func TestBridgeWithoutBannedSites(t *testing.T) {
	for _, c := range []struct {
		name, want string
		extra      []string
		sites      Sites
	}{
		{"the browser ignores the list", "does not use the list", []string{fakeIgnoresList}, newBanList([]string{"banned.test"}, false, madeComputer)},
		{"the list is lost", whyNoList, nil, newBanList(nil, true, madeComputer)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			f.sites, f.bridge.extra, f.bridge.checking = c.sites, c.extra, 200*time.Millisecond
			a := dial(t, f.open("shop/api"))
			if failed := failure(a.call("Browser.getVersion", "", "")); !strings.Contains(failed, c.want) {
				t.Errorf("got %q", failed)
			}
			f.bridge.mu.Lock()
			browsers := len(f.bridge.browsers)
			f.bridge.mu.Unlock()
			if browsers != 0 {
				t.Error("there is a browser")
			}
			if used, err := f.p.InUse(f.profile.ID); used || err != nil {
				t.Error(used, err)
			}
			if c.name == "the list is lost" && f.received() != "" {
				t.Error("a browser was started")
			}
		})
	}
}
