package client

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	shared "foxterm/internal/domain/screen"
	"foxterm/internal/infra/clipfiles"
	"foxterm/internal/infra/screen/screentest"
)

// clipPair is a client that has control of the screen of a host, and the clipboards of both.
type clipPair struct {
	*page
	app         *app
	system      *screentest.System
	client      *Client
	here, there *screentest.Clipboard
	files       string // the folder where files arrive here
}

func newClipPair(t *testing.T, through func(Open) Open) *clipPair {
	t.Helper()
	a, system := newScreenHost(t)
	p := &clipPair{app: a, system: system, here: &screentest.Clipboard{}, there: &screentest.Clipboard{}, files: filepath.Join(t.TempDir(), "clipboard")}
	system.AllowClipboard(p.there)
	a.desk = newDesk(p.here, clipfiles.New(p.files))
	open := a.open
	if through != nil {
		open = through(open)
	}
	p.client, _ = a.client(open)
	p.page = showScreen(t, p.client, false)
	eventually(t, "the screen", p.is(ScreenOn))
	return p
}

func (p *clipPair) control(take bool) {
	p.t.Helper()
	p.send(fmt.Sprintf(`{"type":"control","take":%t}`, take))
	eventually(p.t, "control", func() bool { s := p.state().Screen; return s != nil && (s.Holder != "") == take })
	eventually(p.t, "the clipboard", func() bool {
		p.client.mu.Lock()
		v := p.client.screen
		p.client.mu.Unlock()
		v.mu.Lock()
		defer v.mu.Unlock()
		return (v.clip != nil) == take
	})
}

func (p *clipPair) key(code string) {
	p.send(`{"type":"input","inputs":[{"kind":"key","key":"` + code + `","down":true},{"kind":"key","key":"` + code + `"}]}`)
}

func (p *clipPair) notice() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.notices, "\n")
}

func (p *clipPair) moving() []clipMoveNews {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.moves
}

type clipResult struct {
	data []byte
	err  error
}

func pasteIn(t *testing.T, b *screentest.Clipboard, kind shared.ClipKind) <-chan clipResult {
	out := make(chan clipResult, 1)
	go func() {
		data, err := b.Paste(t.Context(), kind)
		out <- clipResult{data, err}
	}()
	return out
}

func got(t *testing.T, c <-chan clipResult) clipResult {
	t.Helper()
	select {
	case r := <-c:
		return r
	case <-time.After(30 * time.Second):
		t.Fatal("nothing was pasted, and no error either")
		return clipResult{}
	}
}

func TestCopyText(t *testing.T) {
	p := newClipPair(t, nil)
	p.here.CopyText("before control")
	p.control(true)
	eventually(t, "the offer", p.there.Offered)
	if r := got(t, pasteIn(t, p.there, shared.ClipText)); string(r.data) != "before control" || r.err != nil {
		t.Errorf("%q %v", r.data, r.err)
	}
	p.here.CopyText("héllo\nwörld 🦊")
	eventually(t, "the next offer", func() bool { return p.there.Offers() == 2 })
	if r := got(t, pasteIn(t, p.there, shared.ClipText)); string(r.data) != "héllo\nwörld 🦊" || r.err != nil {
		t.Errorf("%q %v", r.data, r.err)
	}

	// The other way it is here before anybody pastes it, and stays when the connection ends.
	picture := bytes.Repeat([]byte("png"), 1<<20)
	p.there.Copy(map[shared.ClipKind][]byte{shared.ClipText: []byte("from \xff there"), shared.ClipImage: picture})
	eventually(t, "the copy", p.here.Offered)
	if n := p.there.Offers(); n != 2 {
		t.Error("what came from the host was announced to it")
	}
	p.Close()
	<-p.served
	if r := got(t, pasteIn(t, p.here, shared.ClipText)); string(r.data) != "from \uFFFD there" || r.err != nil {
		t.Errorf("%q %v", r.data, r.err)
	}
	if r := got(t, pasteIn(t, p.here, shared.ClipImage)); !bytes.Equal(r.data, picture) || r.err != nil {
		t.Error(len(r.data), r.err)
	}
	if p.notice() != "" {
		t.Error(p.notice())
	}
}

func TestCopyNeedsControl(t *testing.T) {
	p := newClipPair(t, nil)
	p.here.CopyText("private")
	p.there.CopyText("private too")
	time.Sleep(100 * time.Millisecond)
	if p.there.Offered() || p.here.Offered() || p.here.Reads() != 0 || p.there.Reads() != 0 {
		t.Error("the clipboard goes to the other computer without control")
	}
	p.control(true)
	eventually(t, "the offer", p.there.Offered)
	if p.here.Reads() != 0 {
		t.Error("the contents were read before the host has asked")
	}
	p.control(false)
	eventually(t, "it is taken back", func() bool { return !p.there.Offered() })
	p.here.CopyText("private again")
	time.Sleep(100 * time.Millisecond)
	if p.there.Offered() || p.here.Reads() != 0 {
		t.Error("the clipboard goes on without control")
	}
}

func TestCopyIsNotAllowed(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*testing.T, *clipPair)
		want   string
	}{
		"not in the dialog": {func(_ *testing.T, p *clipPair) { p.system.AllowClipboard(nil) }, api.ClipNotAllowed},
		"turned off": {func(t *testing.T, p *clipPair) {
			if err := p.app.access.SetScreenClipboard(false); err != nil {
				t.Fatal(err)
			}
		}, api.ClipOff},
	} {
		t.Run(name, func(t *testing.T) {
			a, system := newScreenHost(t)
			p := &clipPair{app: a, system: system, here: &screentest.Clipboard{}, there: &screentest.Clipboard{}}
			system.AllowClipboard(p.there)
			a.desk = newDesk(p.here, nil)
			c.change(t, p)
			p.client, _ = a.client(a.open)
			p.page = showScreen(t, p.client, false)
			eventually(t, "the screen", p.is(ScreenOn))
			p.here.CopyText("x")
			p.send(`{"type":"control","take":true}`)
			eventually(t, "control", func() bool { return p.state().Screen.Holder != "" })
			if got := p.state().Screen.Clipboard; got != c.want {
				t.Errorf("%q", got)
			}
			time.Sleep(50 * time.Millisecond)
			if p.there.Offered() {
				t.Error("it was offered")
			}
		})
	}
}

func TestCopyTooLarge(t *testing.T) {
	p := newClipPair(t, nil)
	p.control(true)
	p.here.CopyText(strings.Repeat("x", shared.ClipText.Max()+1))
	eventually(t, "the offer", p.there.Offered)
	if r := got(t, pasteIn(t, p.there, shared.ClipText)); r.err == nil {
		t.Error(len(r.data), "bytes were pasted")
	}
	want := "What was copied could not be copied to Desktop. Text can have up to 1 MB, and a picture up to 32 MB."
	eventually(t, "the notice", func() bool { return p.notice() == want })
	p.there.CopyText(strings.Repeat("x", shared.ClipText.Max()+1))
	eventually(t, "the other notice", func() bool { return strings.Contains(p.notice(), "could not be copied here. Text can have up to 1 MB") })
}

// On a network with a delay, what was copied last is there after the next key, and both computers agree.
func TestLastCopyWins(t *testing.T) {
	var n *network
	p := newClipPair(t, func(open Open) Open {
		n = newNetwork(open)
		n.delay = func() time.Duration { return 100 * time.Millisecond } // 200 ms there and back
		return n.Open
	})
	p.control(true)
	pasted := make(chan string, 100)
	p.there.OnPaste(func([]shared.ClipKind) {
		go func() {
			r := <-pasteIn(t, p.there, shared.ClipText)
			pasted <- string(r.data)
		}()
	})
	for i := range 5 {
		want := fmt.Sprint("copy ", i)
		p.here.CopyText(want)
		p.key("KeyV") // at once
		select {
		case got := <-pasted:
			if got != want {
				t.Errorf("%q was pasted, want %q", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("nothing was pasted")
		}
	}
	// Both copy at the same time. What was copied here wins on both.
	for i := range 5 {
		mine := fmt.Sprint("mine ", i)
		p.there.CopyText(fmt.Sprint("theirs ", i))
		p.here.CopyText(mine)
		eventually(t, "the offer", p.there.Offered)
		time.Sleep(400 * time.Millisecond)
		a, b := got(t, pasteIn(t, p.here, shared.ClipText)), got(t, pasteIn(t, p.there, shared.ClipText))
		if string(a.data) != mine || string(b.data) != mine {
			t.Errorf("%q here and %q there, want %q", a.data, b.data, mine)
		}
	}
	// One after the other, the last one wins too.
	offers := p.there.Offers()
	p.here.CopyText("first")
	eventually(t, "the offer", func() bool { return p.there.Offers() > offers })
	p.there.CopyText("second")
	eventually(t, "the copy", p.here.Offered)
	if r := got(t, pasteIn(t, p.here, shared.ClipText)); string(r.data) != "second" {
		t.Errorf("%q", r.data)
	}
}

// uriList is what a file manager copies. The paths are those of Linux, the only system with a shared clipboard.
func uriList(t *testing.T, paths ...string) []byte {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("FoxTerm cannot copy files between two computers on Windows yet")
	}
	out := ""
	for _, p := range paths {
		out += (&url.URL{Scheme: "file", Path: p}).String() + "\r\n"
	}
	return []byte(out)
}

func pathsOf(t *testing.T, list []byte) (out []string) {
	t.Helper()
	for line := range strings.Lines(string(list)) {
		u, err := url.Parse(strings.TrimSpace(line))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, u.Path)
	}
	return out
}

func filesIn(t *testing.T, folder string) (n int) {
	t.Helper()
	_ = filepath.WalkDir(folder, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestCopyFiles(t *testing.T) {
	p := newClipPair(t, nil)
	p.control(true)
	from := t.TempDir()
	big := bytes.Repeat([]byte("0123456789"), 300_000)
	if err := os.MkdirAll(filepath.Join(from, "folder", "in it"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"a file.txt": []byte("hello"), "folder/big": big, "folder/empty": nil} {
		if err := os.WriteFile(filepath.Join(from, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(from, "folder", "link")); err != nil {
		t.Fatal(err)
	}
	list := map[shared.ClipKind][]byte{shared.ClipFiles: uriList(t, filepath.Join(from, "a file.txt"), filepath.Join(from, "folder"))}
	check := func(list []byte, not string) {
		t.Helper()
		paths := pathsOf(t, list)
		if len(paths) != 2 || strings.HasPrefix(paths[0], not) {
			t.Fatalf("%q", paths)
		}
		if b, err := os.ReadFile(paths[0]); string(b) != "hello" || filepath.Base(paths[0]) != "a file.txt" {
			t.Errorf("%q %v", b, err)
		}
		if b, err := os.ReadFile(filepath.Join(paths[1], "big")); !bytes.Equal(b, big) {
			t.Error(len(b), err)
		}
		for _, name := range []string{"empty", "in it"} {
			if _, err := os.Stat(filepath.Join(paths[1], name)); err != nil {
				t.Error(err)
			}
		}
		if _, err := os.Lstat(filepath.Join(paths[1], "link")); err == nil {
			t.Error("a link has arrived")
		}
	}

	p.here.Copy(list)
	eventually(t, "the offer", p.there.Offered)
	r := got(t, pasteIn(t, p.there, shared.ClipFiles))
	if r.err != nil {
		t.Fatal(r.err)
	}
	check(r.data, from)
	if again := got(t, pasteIn(t, p.there, shared.ClipFiles)); !bytes.Equal(again.data, r.data) {
		t.Error("they were sent again")
	}

	p.there.Copy(list)
	eventually(t, "the copy", p.here.Offered)
	time.Sleep(50 * time.Millisecond)
	if n := filesIn(t, p.files); n != 0 {
		t.Error(n, "files are here before they are pasted")
	}
	r = got(t, pasteIn(t, p.here, shared.ClipFiles))
	if r.err != nil {
		t.Fatal(r.err)
	}
	check(r.data, from)
	eventually(t, "both notices about the link", func() bool { return strings.Count(p.notice(), "A link or special file was not copied.") == 2 })
	// They are on this computer now, so they stay when control ends.
	p.control(false)
	time.Sleep(50 * time.Millisecond)
	if !p.here.Offered() {
		t.Error("the files are not in the clipboard anymore")
	}

	// Files that were never pasted go with the control.
	p.control(true)
	p.there.Copy(list)
	eventually(t, "the copy", func() bool { return p.here.Offers() == 2 })
	p.control(false)
	eventually(t, "it is taken back", func() bool { return !p.here.Offered() })
}

func TestCopyFilesFails(t *testing.T) {
	p := newClipPair(t, nil)
	p.control(true)
	for i, b := range []*screentest.Clipboard{p.here, p.there} {
		to := []*screentest.Clipboard{p.there, p.here}[i]
		offers := to.Offers()
		b.Copy(map[shared.ClipKind][]byte{shared.ClipFiles: uriList(t, "/no/such/file.txt")})
		eventually(t, "the offer", func() bool { return to.Offers() > offers })
		if r := got(t, pasteIn(t, to, shared.ClipFiles)); r.err == nil {
			t.Errorf("%q", r.data)
		}
		where := []string{"to Desktop", "here"}[i]
		eventually(t, "the notice", func() bool {
			return strings.Contains(p.notice(), "The files could not be copied "+where+". “file.txt” cannot be read.")
		})
	}
}

func TestLargeFilesAreAskedAbout(t *testing.T) {
	before := askAbove
	askAbove = 1000
	t.Cleanup(func() { askAbove = before })
	p := newClipPair(t, nil)
	p.control(true)
	file := filepath.Join(t.TempDir(), "large")
	if err := os.WriteFile(file, make([]byte, 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	list := map[shared.ClipKind][]byte{shared.ClipFiles: uriList(t, file)}
	for _, toHost := range []bool{true, false} {
		from, to := p.here, p.there
		if !toHost {
			from, to = to, from
		}
		offers := to.Offers()
		from.Copy(list)
		eventually(t, "the offer", func() bool { return to.Offers() > offers })
		for _, yes := range []bool{false, true} {
			r := pasteIn(t, to, shared.ClipFiles)
			eventually(t, "the question", func() bool {
				m := p.moving()
				return len(m) == 1 && m[0].Asks && m[0].ToHost == toHost && m[0].Count == 1 && m[0].Size == 5000
			})
			select {
			case r := <-r:
				t.Fatal("it did not wait", r)
			case <-time.After(50 * time.Millisecond):
			}
			p.send(fmt.Sprintf(`{"type":"move","id":%d,"take":%t}`, p.moving()[0].ID, yes))
			if r := got(t, r); (r.err == nil) != yes || (len(r.data) > 0) != yes {
				t.Errorf("to the host %t, answer %t: %q %v", toHost, yes, r.data, r.err)
			}
			eventually(t, "it is over", func() bool { return len(p.moving()) == 0 })
		}
	}
	if p.notice() != "" {
		t.Error(p.notice()) // whoever cancels knows it
	}
}

// Cancelling and everything that ends control leave nothing behind, and nothing is pasted.
func TestCopyFilesEnds(t *testing.T) {
	slowly := func(open Open) Open {
		n := newNetwork(open)
		return n.Open
	}
	for name, end := range map[string]func(*clipPair){
		"cancel":  func(p *clipPair) { p.send(fmt.Sprintf(`{"type":"move","id":%d,"take":false}`, p.moving()[0].ID)) },
		"stop":    func(p *clipPair) { p.system.Last().End(shared.ErrEnded) },
		"release": func(p *clipPair) { p.send(`{"type":"control","take":false}`) },
		"close":   func(p *clipPair) { p.Close() },
	} {
		for _, toHost := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, to the host %t", name, toHost), func(t *testing.T) {
				t.Parallel()
				p := newClipPair(t, slowly)
				p.control(true)
				file := filepath.Join(t.TempDir(), "large")
				if err := os.WriteFile(file, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Truncate(file, 90<<20); err != nil { // below askAbove
					t.Fatal(err)
				}
				from, to := p.here, p.there
				if !toHost {
					from, to = to, from
				}
				from.Copy(map[shared.ClipKind][]byte{shared.ClipFiles: uriList(t, file)})
				eventually(t, "the offer", to.Offered)
				r := pasteIn(t, to, shared.ClipFiles)
				eventually(t, "progress", func() bool { m := p.moving(); return len(m) == 1 && m[0].Done > 0 })
				start := time.Now()
				end(p)
				if r := got(t, r); r.err == nil {
					t.Skip("it was faster than the end") // on a very fast computer
				}
				if d := time.Since(start); d > time.Second {
					t.Error("it took", d)
				}
				folder := p.files
				if toHost {
					folder = filepath.Join(filepath.Dir(p.app.socket), "clipboard")
				}
				eventually(t, "nothing is left", func() bool { return filesIn(t, folder) == 0 })
			})
		}
	}
}

// Files must not hold up what the user types. The goal is at most 30 ms more for 95% of the keys. TEST_DOWNLOAD
// sets how many MB there are.
func TestInputDuringFiles(t *testing.T) {
	t.Run("fast", func(t *testing.T) { inputDuringFiles(t, 64, nil) })
	t.Run("50 Mbit", func(t *testing.T) {
		inputDuringFiles(t, 16, func(open Open) Open { return slowBoth(open, 50*1_000_000/8) })
	})
}

func inputDuringFiles(t *testing.T, size int64, through func(Open) Open) {
	if s := os.Getenv("TEST_DOWNLOAD"); s != "" {
		var err error
		if size, err = strconv.ParseInt(s, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	size <<= 20
	before := askAbove
	askAbove = 1 << 60
	t.Cleanup(func() { askAbove = before })
	p := newClipPair(t, through)
	p.control(true)
	file := filepath.Join(t.TempDir(), "large")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(file, size); err != nil {
		t.Fatal(err)
	}
	c := p.system.Last()
	key := func() time.Duration {
		n, start := len(c.Inputs()), time.Now()
		p.send(`{"type":"input","inputs":[{"kind":"wheel","y":1}]}`)
		for len(c.Inputs()) == n {
			if time.Since(start) > 5*time.Second {
				t.Fatal("the input did not arrive")
			}
			time.Sleep(50 * time.Microsecond)
		}
		return time.Since(start)
	}
	p95 := func(took []time.Duration) time.Duration { slices.Sort(took); return took[len(took)*95/100] }
	var alone []time.Duration
	for range 200 {
		alone = append(alone, key())
		time.Sleep(2 * time.Millisecond)
	}
	for _, toHost := range []bool{true, false} {
		from, to := p.here, p.there
		if !toHost {
			from, to = to, from
		}
		offers := to.Offers()
		from.Copy(map[shared.ClipKind][]byte{shared.ClipFiles: uriList(t, file)})
		eventually(t, "the offer", func() bool { return to.Offers() > offers })
		start, r := time.Now(), pasteIn(t, to, shared.ClipFiles)
		var during []time.Duration
		for done := false; !done; {
			during = append(during, key())
			select {
			case r := <-r:
				if r.err != nil {
					t.Fatal(r.err)
				}
				done = true
			case <-time.After(2 * time.Millisecond):
			}
		}
		a, d := p95(alone), p95(during)
		t.Logf("to the host %t: 95%% of %d inputs in %v, and %v alone, %d MB in %v", toHost, len(during), d, a, size>>20, time.Since(start).Round(time.Millisecond))
		if d > a+30*time.Millisecond {
			t.Error("files hold up the input")
		}
	}
}
