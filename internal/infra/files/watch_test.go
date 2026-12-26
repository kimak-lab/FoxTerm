package files

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/files"
)

// reports collects what a Watcher reports.
type reports chan []files.Change

// startWatch watches with a new Watcher, which is stopped at the end of the test.
func startWatch(t *testing.T, dir string, folders, names []string) (*Watcher, reports) {
	t.Helper()
	w, r := &Watcher{}, make(reports, 1000)
	t.Cleanup(w.Stop)
	w.Watch(dir, folders, names, func(c []files.Change) { r <- c })
	return w, r
}

// pollingEvery changes the pauses of the watchers that are started after it, for one test.
func pollingEvery(t *testing.T, poll, fresh time.Duration) {
	t.Helper()
	oldPoll, oldFresh := pollEvery, freshFor
	pollEvery, freshFor = poll, fresh
	// Cleanups run in reverse, so the watchers of the test have stopped by then.
	t.Cleanup(func() { pollEvery, freshFor = oldPoll, oldFresh })
}

// expect waits at most a second for reports that have all of want, in any order.
func (r reports) expect(t *testing.T, want ...files.Change) {
	t.Helper()
	deadline := time.After(time.Second)
	var got []files.Change
	for {
		if !slices.ContainsFunc(want, func(c files.Change) bool { return !slices.Contains(got, c) }) {
			return
		}
		select {
		case c := <-r:
			got = append(got, c...)
		case <-deadline:
			t.Fatalf("after a second: got %+v, want %+v", got, want)
		}
	}
}

// drain waits until nothing has been reported for a while.
func (r reports) drain() {
	for {
		select {
		case <-r:
		case <-time.After(3 * pollEvery):
			return
		}
	}
}

// quiet fails the test if something is reported within a few looks.
func (r reports) quiet(t *testing.T) {
	t.Helper()
	select {
	case c := <-r:
		t.Fatalf("reported %+v", c)
	case <-time.After(3 * pollEvery):
	}
}

func file(path string) files.Change       { return files.Change{Path: path} }
func gone(path string) files.Change       { return files.Change{Path: path, Gone: true} }
func folder(path string) files.Change     { return files.Change{Path: path, Folder: true} }
func goneFolder(path string) files.Change { return files.Change{Path: path, Folder: true, Gone: true} }

func do(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// retry does what another program does to the project. On Windows, programs try again, because one
// that looks at a file or folder can make this fail for a moment.
func retry(t *testing.T, f func() error) {
	t.Helper()
	var err error
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if err = f(); err == nil {
			return
		}
	}
	t.Fatal(err)
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	retry(t, func() error { return os.Rename(from, to) })
}

func remove(t *testing.T, path string) {
	t.Helper()
	retry(t, func() error { return os.RemoveAll(path) })
}

// atomicWrite replaces a file the way many editors and agents do.
func atomicWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	write(t, dir, name+".tmp", content)
	rename(t, filepath.Join(dir, filepath.FromSlash(name+".tmp")), filepath.Join(dir, filepath.FromSlash(name)))
}

// With the real pauses: every change has to arrive within a second.
func TestChangesArrive(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "src/cart.ts", "one")
	p := filepath.Join(dir, "src", "cart.ts")
	_, r := startWatch(t, dir, []string{"", "src"}, []string{"src/cart.ts"})

	write(t, dir, "src/cart.ts", "two, longer")
	r.expect(t, file("src/cart.ts"))

	r.drain()
	atomicWrite(t, dir, "src/cart.ts", "three, longer")
	r.expect(t, file("src/cart.ts"))

	// The new file is followed too, not the old one.
	r.drain()
	write(t, dir, "src/cart.ts", "four")
	r.expect(t, file("src/cart.ts"))

	r.drain()
	remove(t, p)
	r.expect(t, gone("src/cart.ts"), folder("src"))

	r.drain()
	write(t, dir, "src/cart.ts", "five")
	r.expect(t, file("src/cart.ts"), folder("src"))

	r.drain()
	write(t, dir, "new.txt", "")
	r.expect(t, folder(""))

	r.drain()
	rename(t, filepath.Join(dir, "new.txt"), filepath.Join(dir, "other.txt"))
	r.expect(t, folder(""))

	// A file takes the place of a folder.
	r.drain()
	remove(t, filepath.Join(dir, "src"))
	write(t, dir, "src", "")
	r.expect(t, goneFolder("src"), gone("src/cart.ts"), folder(""))
}

func TestSameSizeAndTime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the change time is not known")
	}
	dir := t.TempDir()
	write(t, dir, "a", "one")
	p := filepath.Join(dir, "a")
	old := time.Now().Add(-time.Hour)
	do(t, os.Chtimes(p, old, old))
	pollingEvery(t, 20*time.Millisecond, 10*time.Millisecond)
	_, r := startWatch(t, dir, nil, []string{"a"})
	r.quiet(t)
	// The clock of the filesystem only moves every few milliseconds.
	time.Sleep(20 * time.Millisecond)
	write(t, dir, "a", "two")
	do(t, os.Chtimes(p, old, old))
	r.expect(t, file("a"))
}

// A file that was just written is reported once more, because it may have been written again since
// then without its times changing.
func TestFreshFile(t *testing.T) {
	dir := t.TempDir()
	pollingEvery(t, 20*time.Millisecond, time.Second)
	write(t, dir, "a", "one")
	_, r := startWatch(t, dir, nil, []string{"a"})
	r.quiet(t)
	select {
	case c := <-r:
		if !slices.Equal(c, []files.Change{file("a")}) {
			t.Fatalf("%+v", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not reported once more")
	}
	r.quiet(t)
}

func TestNothingChanges(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "src/a", "one")
	write(t, dir, ".env", "KEY=1")
	time.Sleep(150 * time.Millisecond)
	pollingEvery(t, 20*time.Millisecond, 100*time.Millisecond)
	_, r := startWatch(t, dir, []string{"", "src", "missing"}, []string{".env", "src/a", "missing/file", "../outside"})
	r.quiet(t)
	// Replacing a file leaves the folder with the same names, so only the file has changed.
	atomicWrite(t, dir, "src/a", "two, longer")
	select {
	case c := <-r:
		// A look can also come while the temporary file is there.
		if !slices.Contains(c, file("src/a")) && !slices.Equal(c, []files.Change{folder("src")}) {
			t.Fatalf("%+v", c)
		}
	case <-time.After(time.Second):
		t.Fatal("nothing reported")
	}
}

func TestManyWrites(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a", "")
	_, r := startWatch(t, dir, []string{""}, []string{"a"})
	f, err := os.OpenFile(filepath.Join(dir, "a"), os.O_WRONLY|os.O_APPEND, 0)
	do(t, err)
	defer f.Close()
	start := time.Now()
	for i := range 1000 {
		time.Sleep(time.Until(start.Add(time.Duration(i) * time.Millisecond)))
		if _, err := f.WriteString("x"); err != nil {
			t.Fatal(err)
		}
	}
	took := time.Since(start)
	do(t, f.Close())
	time.Sleep(3 * pollEvery)
	// One for every look, and one more after the last write.
	most := int(took/pollEvery) + 3
	t.Logf("1000 writes in %v: %d reports", took, len(r))
	if len(r) == 0 || len(r) > most {
		t.Errorf("%d reports, want 1 to %d", len(r), most)
	}
	r.drain()
	r.quiet(t)
}

// Watching again, with more, does not lose what has changed before.
func TestWatchAgain(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a", "one")
	write(t, dir, "b", "one")
	pollingEvery(t, 200*time.Millisecond, 10*time.Millisecond)
	w, r := startWatch(t, dir, nil, []string{"a"})
	write(t, dir, "a", "two, longer")
	w.Watch(dir, nil, []string{"a", "b"}, func(c []files.Change) { r <- c })
	r.expect(t, file("a"))
	r.drain()
	write(t, dir, "b", "two, longer")
	r.expect(t, file("b"))

	// A file that is closed is not watched anymore.
	r.drain()
	w.Watch(dir, nil, []string{"b"}, func(c []files.Change) { r <- c })
	write(t, dir, "a", "three, even longer")
	r.quiet(t)
}

func TestStop(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a", "one")
	pollingEvery(t, time.Millisecond, time.Millisecond)
	before := runtime.NumGoroutine()
	var w Watcher
	var mu sync.Mutex
	count := 0
	report := func([]files.Change) {
		mu.Lock()
		defer mu.Unlock()
		count++
	}
	w.Stop()
	for i := range 50 {
		w.Watch(dir, []string{""}, []string{"a"}, report)
		write(t, dir, "a", strconv.Itoa(i))
		// Without anything to watch, like when the panel is closed.
		w.Watch(dir, nil, nil, report)
	}
	mu.Lock()
	n := count
	mu.Unlock()
	write(t, dir, "a", "after the end")
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	if count != n {
		t.Error("reported after it stopped")
	}
	mu.Unlock()

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 50 {
				w.Watch(dir, []string{""}, []string{"a"}, report)
				if i%2 == 0 {
					w.Stop()
				}
			}
		})
	}
	wg.Wait()
	w.Stop()
	for deadline := time.Now().Add(time.Second); runtime.NumGoroutine() > before; {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines, before %d", runtime.NumGoroutine(), before)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestProjectFolderMovedAndRemoved(t *testing.T) {
	base := t.TempDir()
	dir, away := filepath.Join(base, "project"), filepath.Join(base, "away")
	write(t, dir, "src/a", "one")
	_, r := startWatch(t, dir, []string{"", "src"}, []string{"src/a"})

	rename(t, dir, away)
	r.expect(t, goneFolder(""), goneFolder("src"), gone("src/a"))
	r.drain()
	rename(t, away, dir)
	r.expect(t, folder(""), folder("src"), file("src/a"))
	r.drain()
	remove(t, dir)
	r.expect(t, goneFolder(""), goneFolder("src"), gone("src/a"))
	r.drain()
	write(t, dir, "src/a", "two")
	r.expect(t, folder(""), folder("src"), file("src/a"))
}

// Other programs can replace and delete what is watched. On Windows that fails while a file is open
// without sharing it for that, so this looks all the time.
func TestReplacedWhileWatched(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "src/a", "")
	pollingEvery(t, time.Millisecond, time.Millisecond)
	startWatch(t, dir, []string{"", "src"}, []string{"src/a"})
	p := filepath.Join(dir, "src", "a")
	for range 200 {
		write(t, dir, "src/b", "b")
		rename(t, filepath.Join(dir, "src", "b"), p)
		retry(t, func() error { return os.Remove(p) })
		write(t, dir, "src/a", "a")
	}
	remove(t, filepath.Join(dir, "src"))
}

func TestMaxWatched(t *testing.T) {
	dir := t.TempDir()
	var folders []string
	for i := range MaxWatched + 10 {
		folders = append(folders, strconv.Itoa(i))
	}
	w, _ := startWatch(t, dir, folders, []string{"file", "file"})
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.items) != MaxWatched || w.items[0] != (watched{path: "file", last: stamp{gone: true}, known: true}) {
		t.Errorf("%d watched, the first is %+v", len(w.items), w.items[0])
	}
}

func BenchmarkPoll(b *testing.B) {
	dir := b.TempDir()
	folders := []string{""}
	for i := range 10 {
		name := "f" + strconv.Itoa(i)
		folders = append(folders, name)
		for j := range 100 {
			p := filepath.Join(dir, name, strconv.Itoa(j))
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(p, nil, 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	for j := range files.MaxEntries {
		p := filepath.Join(dir, "big", strconv.Itoa(j))
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, nil, 0o600)
	}
	for _, c := range []struct {
		name    string
		folders []string
		names   []string
	}{
		{"panel with 10 folders of 100 files", folders, []string{"f1/1"}},
		{"one folder of 5000 files", []string{"big"}, nil},
	} {
		b.Run(c.name, func(b *testing.B) {
			var w Watcher
			defer w.Stop()
			w.Watch(dir, c.folders, c.names, func([]files.Change) {})
			for b.Loop() {
				w.poll(nil)
			}
		})
	}
}
