package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	localfiles "foxterm/internal/infra/files"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFilesFromHere(t *testing.T) {
	a := newApp(t)
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("<line> & more\n", files.MaxSize/10)
	writeFile(t, filepath.Join(p.Path, "src", "large.txt"), large)
	writeFile(t, filepath.Join(p.Path, ".env"), "TOKEN=very-secret")
	writeFile(t, filepath.Join(p.Path, "image"), "a\x00b")
	c, _ := a.client(a.open)
	eventually(t, "online", isOnline(c))
	ctx, id := t.Context(), "h1:"+p.ID

	list, err := c.ListFiles(ctx, id, "")
	want := []files.Entry{{Name: "src", Dir: true}, {Name: ".env"}, {Name: "image"}}
	if err != nil || !slices.Equal(list.Entries, want) {
		t.Errorf("%v %+v", err, list)
	}
	// The same as on the host.
	for _, path := range []string{"src/large.txt", "image", ".env"} {
		got, err := c.ReadFile(ctx, id, path, false)
		here, hereErr := localfiles.Read(p.Path, path, false)
		if err != nil || hereErr != nil || got != here {
			t.Errorf("%s: %v %v, %d and %d bytes of text", path, err, hereErr, len(got.Text), len(here.Text))
		}
	}
	if env, err := c.ReadFile(ctx, id, ".env", true); err != nil || env.Text != "TOKEN=very-secret" || !env.Secret {
		t.Errorf("%v %+v", err, env)
	}
	// More paths than the host looks at in one request.
	paths := append([]string{"image", "gone", "src"}, slices.Repeat([]string{"image"}, api.MaxFilesExist)...)
	there, err := c.FilesExist(ctx, id, paths)
	if err != nil || len(there) != len(paths) || !there[0] || there[1] || there[2] || !there[3] || there[len(there)-1] {
		t.Error(err, there)
	}

	var e *api.Error
	if _, err := c.ReadFile(ctx, id, "gone", false); !errors.As(err, &e) || e.Code != api.NotFound || strings.Contains(e.Message, p.Path) {
		t.Error(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.ReadFile(cancelled, id, "src/large.txt", false); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	// The place for a transfer is free again after all of this.
	if _, err := c.ListFiles(ctx, id, ""); err != nil {
		t.Error(err)
	}
}

// What waits for another transfer when the connection is lost is not sent over the next one.
func TestFilesDoNotWaitForAnotherConnection(t *testing.T) {
	a := newApp(t)
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n := newNetwork(a.open)
	c, _ := a.client(n.Open)
	eventually(t, "online", isOnline(c))
	l, err := c.online()
	if err != nil {
		t.Fatal(err)
	}
	l.files <- struct{}{} // another transfer runs
	waiting := make(chan error, 1)
	go func() {
		_, err := c.ListFiles(context.Background(), "h1:"+p.ID, "")
		waiting <- err
	}()
	time.Sleep(100 * time.Millisecond)
	n.set(false, true)
	select {
	case err := <-waiting:
		if err != error(errLost) {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it waits on")
	}
	eventually(t, "offline", func() bool { return c.State().Status != Online })
	if _, err := c.ListFiles(t.Context(), "h1:"+p.ID, ""); err != errOffline {
		t.Error(err)
	}
}

func TestHostWithoutFiles(t *testing.T) {
	s := newStranger(t, api.FeatureAgents, api.FeaturePorts)
	s.set("projects", struct{}{})
	c := Start(Config{Host: s.host("Desktop"), Key: newKey(t), App: "client", Open: s.open,
		OnOutput: func(session.Output) {}, OnChange: func() {}})
	t.Cleanup(c.Close)
	// It works as before.
	eventually(t, "online", isOnline(c))

	const old = "FoxTerm on Desktop is too old for this. Update it there."
	_, list := c.ListFiles(t.Context(), "h:p", "")
	_, read := c.ReadFile(t.Context(), "h:p", "a", false)
	_, exist := c.FilesExist(t.Context(), "h:p", []string{"a"})
	for _, err := range []error{list, read, exist} {
		if err == nil || err.Error() != old {
			t.Error(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, op := range s.asked {
		if strings.HasPrefix(op, "files-") {
			t.Error("asked an earlier version for", op)
		}
	}
}

// The answers of a host are not trusted.
func TestStrangeFiles(t *testing.T) {
	s := newStranger(t, api.FeatureFiles)
	s.set("projects", struct{}{})
	c := Start(Config{Host: s.host("Desktop"), Key: newKey(t), App: "client", Open: s.open,
		OnOutput: func(session.Output) {}, OnChange: func() {}})
	t.Cleanup(c.Close)
	eventually(t, "online", isOnline(c))
	ctx := t.Context()

	names := []files.Entry{{Name: ""}, {Name: "."}, {Name: ".."}, {Name: "a/b"}, {Name: "a\x00"}, {Name: strings.Repeat("a", 2000)},
		{Name: "twice", Dir: true}, {Name: "twice"}, {Name: "x\u202ey"}}
	for i := range files.MaxEntries {
		names = append(names, files.Entry{Name: "n" + strconv.Itoa(i)})
	}
	body, err := json.Marshal(files.Listing{Entries: names})
	if err != nil {
		t.Fatal(err)
	}
	s.set(api.FilesList, api.FilePart{Data: body})
	list, err := c.ListFiles(ctx, "h:p", "")
	if err != nil || !list.Truncated || len(list.Entries) != files.MaxEntries ||
		list.Entries[0] != (files.Entry{Name: "twice", Dir: true}) || list.Entries[1].Name != "x\u202ey" {
		t.Error(err, len(list.Entries), list.Truncated)
	}
	s.set(api.FilesList, api.FilePart{Data: []byte("no JSON")})
	if _, err := c.ListFiles(ctx, "h:p", ""); err != errBadFiles {
		t.Error(err)
	}

	// Text of a secret file that was not asked for is dropped, and the rest is not asked for.
	s.set(api.FilesRead, api.FileStart{File: files.File{Secret: true, Text: "secret", Size: -5, LinkedTo: "a\x00"},
		FilePart: api.FilePart{Data: []byte("secret"), Next: 1}})
	got, err := c.ReadFile(ctx, "h:p", ".env", false)
	if err != nil || got != (files.File{Secret: true}) {
		t.Errorf("%v %+v", err, got)
	}
	s.set(api.FilesRead, api.FileStart{FilePart: api.FilePart{Data: []byte("a\x00b")}})
	if got, err := c.ReadFile(ctx, "h:p", "a", false); err != nil || !got.Binary || got.Text != "" {
		t.Errorf("%v %+v", err, got)
	}
	// Pieces without end, and empty ones that say that there is more.
	for _, part := range []api.FilePart{{Data: make([]byte, 1<<20), Next: 1}, {Next: 1}} {
		s.set(api.FilesRead, api.FileStart{FilePart: api.FilePart{Data: []byte("a"), Next: 1}})
		s.set(api.FilesMore, part)
		if _, err := c.ReadFile(ctx, "h:p", "a", false); err != errBadFiles {
			t.Error(len(part.Data), err)
		}
	}

	s.set(api.FilesRead, &api.Error{Code: api.Failed, Message: "a\x1b[31m\u202e\nb" + strings.Repeat("c", 1000)})
	var e *api.Error
	if _, err := c.ReadFile(ctx, "h:p", "a", false); !errors.As(err, &e) || len([]rune(e.Message)) > maxReason+1 ||
		strings.ContainsAny(e.Message, "\x1b\u202e\n") {
		t.Errorf("%q", err)
	}
}

// slow passes on what the host sends at a limited speed. It takes no more than it has passed on, so
// that the host has to wait, as with a real network.
func slow(open Open, bytesPerSecond int) Open { return limited(open, bytesPerSecond, false) }

// slowBoth also limits what the client sends.
func slowBoth(open Open, bytesPerSecond int) Open { return limited(open, bytesPerSecond, true) }

func limited(open Open, bytesPerSecond int, both bool) Open {
	return func(ctx context.Context, address, command string) (net.Conn, string, error) {
		server, command, err := open(ctx, address, command)
		if err != nil {
			return nil, "", err
		}
		client, inner := net.Pipe()
		slowly := func(to, from net.Conn) {
			defer to.Close()
			buffer := make([]byte, 4<<10)
			// When the line is free again. So the speed holds, also if sleeping takes longer than asked.
			free := time.Now()
			for {
				n, err := from.Read(buffer)
				if n > 0 {
					if now := time.Now(); free.Before(now.Add(-10 * time.Millisecond)) {
						free = now
					}
					free = free.Add(time.Duration(n) * time.Second / time.Duration(bytesPerSecond))
					time.Sleep(time.Until(free))
					if _, err := to.Write(buffer[:n]); err != nil {
						return
					}
				}
				if err != nil {
					return
				}
			}
		}
		go slowly(inner, server)
		if both {
			go slowly(server, inner)
		} else {
			go func() {
				_, _ = io.Copy(server, inner)
				server.Close()
			}()
		}
		return client, command, nil
	}
}

// What is typed shows at most 30 ms later, at the 95th percentile, while files of 2 MB are read again
// and again. TEST_MBITS sets the speed of the network.
func TestTypingWhileFilesAreRead(t *testing.T) {
	mbits := 50
	if s := os.Getenv("TEST_MBITS"); s != "" {
		var err error
		if mbits, err = strconv.Atoi(s); err != nil {
			t.Fatal(err)
		}
	}
	a := newApp(t)
	a.useFakeShell()
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(p.Path, "large"), strings.Repeat("0123456789abcde\n", files.MaxSize/16))
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	c, s := a.client(slow(a.open, mbits*1_000_000/8))
	eventually(t, "online", isOnline(c))
	eventually(t, "the terminal", func() bool { return len(c.Projects()) == 1 && len(c.Projects()[0].Terminals) == 1 })
	id := "h1:" + info.ID
	shown, err := c.Attach(id)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the prompt", func() bool { return s.has(shown.Viewer, fakecli.Prompt) })

	// One key at a time: how long until the terminal shows it.
	measure := func(keys int) []time.Duration {
		out := make([]time.Duration, 0, keys)
		for i := range keys {
			// Not always at the same point of a piece.
			time.Sleep(time.Duration(5+rand.IntN(40)) * time.Millisecond)
			before := s.received()
			start := time.Now()
			key := "x"
			if i%40 == 39 {
				key = "\r"
			}
			typed := make(chan error, 1)
			go func() { typed <- c.Input(id, shown.Viewer, key, "") }()
			for s.received() == before {
				if time.Since(start) > 10*time.Second {
					t.Fatal("nothing shows")
				}
				time.Sleep(200 * time.Microsecond)
			}
			out = append(out, time.Since(start))
			if err := <-typed; err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(out)
		return out
	}
	percentile := func(list []time.Duration, p int) time.Duration { return list[(len(list)-1)*p/100] }

	const keys = 200
	quiet := measure(keys)

	ctx, cancel := context.WithCancel(t.Context())
	var reading sync.WaitGroup
	var reads int
	var took time.Duration
	reading.Go(func() {
		for ctx.Err() == nil {
			start := time.Now()
			file, err := c.ReadFile(ctx, "h1:"+p.ID, "large", false)
			if ctx.Err() != nil {
				return
			}
			if err != nil || len(file.Text) != files.MaxSize {
				t.Error(err, len(file.Text))
				return
			}
			reads, took = reads+1, took+time.Since(start)
		}
	})
	time.Sleep(100 * time.Millisecond)
	busy := measure(keys)
	cancel()
	reading.Wait()
	if reads == 0 {
		t.Fatal("no file was read while typing")
	}
	added := percentile(busy, 95) - percentile(quiet, 95)
	t.Logf("%d Mbit/s: typing takes %v (p95 %v) alone, and %v (p95 %v) while %d files of 2 MB are read, %v each: %v more",
		mbits, percentile(quiet, 50), percentile(quiet, 95), percentile(busy, 50), percentile(busy, 95), reads, took/time.Duration(reads), added)
	if added > 30*time.Millisecond {
		t.Error("typing became slower by", added)
	}
}
