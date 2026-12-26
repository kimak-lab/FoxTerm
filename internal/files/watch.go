package files

// A Watcher polls: it looks at what the user sees again and again, which is only a few folders and
// files. Notifications of the system would not spare that: their number is limited for all programs
// of the user together, some filesystems do not send them, and watching a file that is replaced by
// another needs a watch on its folder, which on macOS opens every file in it.

import (
	"cmp"
	"errors"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
)

// MaxWatched is how many files and folders are watched at most.
const MaxWatched = 1000

// Variables for the tests.
var (
	// pollEvery is the pause between two looks, so changes that are close together are reported as one.
	pollEvery = 300 * time.Millisecond
	// A file that was written this shortly before a look can be written again without any of its
	// times changing, so it is reported once more when it is older.
	freshFor = 100 * time.Millisecond
)

const (
	// The pause grows if looking takes long, so that it takes a tenth of the time at most.
	pollAtMost = 3 * time.Second
	// freshFor for filesystems that only keep whole seconds.
	freshForSeconds = 3 * time.Second
)

// Change says that a watched folder or file is not as it was.
type Change struct {
	Path string `json:"path"`
	// Folder tells that Path was watched as a folder, else as a file.
	Folder bool `json:"folder"`
	// Gone tells that there is no folder or file to read there anymore.
	Gone bool `json:"gone"`
}

// Watcher reports changes of some folders and files of one project. It follows their paths, so it
// also sees a file that was replaced by another one, or made again. Like List and Read, it looks at
// nothing outside of the project folder, and it holds nothing open between two looks.
//
// The zero value watches nothing.
type Watcher struct {
	mu     sync.Mutex
	dir    string
	items  []watched
	report func([]Change)
	// Of the goroutine that looks, which only runs while there is something to watch.
	stop, done chan struct{}
}

type watched struct {
	path   string
	folder bool
	last   stamp
	// known is false if it could not be looked at yet.
	known bool
}

// stamp is what a folder or file looked like.
type stamp struct {
	gone bool

	// Of a file.
	resolved string
	info     fs.FileInfo
	changed  int64
	fresh    bool

	// Of a folder: what is in it, in any order.
	entries int
	sum     uint64
}

var seed = maphash.MakeSeed()

// Watch replaces what is watched by folders and files of the project in dir, with paths as for List
// and Read. Without any, it stops, and nothing is reported after it has returned.
//
// Changes that happen after Watch has returned are reported, so what is read then is up to date.
// report is called from one goroutine at a time and must not call Watch.
func (w *Watcher) Watch(dir string, folders, names []string, report func([]Change)) {
	w.mu.Lock()
	type key struct {
		path   string
		folder bool
	}
	before := map[key]watched{}
	if dir == w.dir {
		for _, item := range w.items {
			before[key{item.path, item.folder}] = item
		}
	}
	var items []watched
	added := map[key]bool{}
	add := func(paths []string, folder bool) {
		for _, p := range paths {
			k := key{p, folder}
			if len(items) == MaxWatched || added[k] {
				continue
			}
			added[k] = true
			item, ok := before[k]
			// What was watched already keeps what it looked like, so that no change gets lost.
			if !ok {
				item = watched{path: p, folder: folder}
				item.last, item.known = look(dir, p, folder)
			}
			items = append(items, item)
		}
	}
	// Files first, so that they are not the ones that are left out.
	add(names, false)
	add(folders, true)
	w.dir, w.items, w.report = dir, items, report

	var done chan struct{}
	switch {
	case len(items) == 0 && w.stop != nil:
		close(w.stop)
		done = w.done
		w.stop, w.done = nil, nil
	case len(items) > 0 && w.stop == nil:
		w.stop, w.done = make(chan struct{}), make(chan struct{})
		go w.run(w.stop, w.done)
	}
	w.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Stop ends all watching.
func (w *Watcher) Stop() { w.Watch("", nil, nil, nil) }

func (w *Watcher) run(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	timer := time.NewTimer(pollEvery)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
		}
		start := time.Now()
		changes, report := w.poll(stop)
		took := time.Since(start)
		if len(changes) > 0 {
			report(changes)
		}
		timer.Reset(max(pollEvery, min(10*took, pollAtMost)))
	}
}

// poll looks at everything once and returns what has changed since the last look.
func (w *Watcher) poll(stop <-chan struct{}) ([]Change, func([]Change)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var changes []Change
	for i := range w.items {
		select {
		case <-stop:
			return nil, nil
		default:
		}
		item := &w.items[i]
		now, ok := look(w.dir, item.path, item.folder)
		if !ok {
			continue
		}
		if !item.known || !now.same(item.last) || item.last.fresh && !now.fresh {
			changes = append(changes, Change{Path: item.path, Folder: item.folder, Gone: now.gone})
		}
		item.last, item.known = now, true
	}
	return changes, w.report
}

func (s stamp) same(o stamp) bool {
	if s.gone || o.gone {
		return s.gone == o.gone
	}
	if s.info == nil || o.info == nil {
		return s.info == o.info && s.entries == o.entries && s.sum == o.sum
	}
	return s.resolved == o.resolved && s.changed == o.changed &&
		s.info.Mode() == o.info.Mode() && s.info.Size() == o.info.Size() &&
		s.info.ModTime().Equal(o.info.ModTime()) && os.SameFile(s.info, o.info)
}

// look returns what a folder or file of the project in dir looks like now. It returns false if that
// cannot be told at the moment. Nothing of a file is read.
func look(dir, name string, folder bool) (stamp, bool) {
	root, resolved, _, err := resolve(dir, cmp.Or(name, "."))
	if err != nil {
		return unreadable(err)
	}
	defer root.Close()
	if folder {
		return lookAtFolder(root, resolved)
	}
	info, err := root.Lstat(resolved)
	if err != nil {
		return unreadable(err)
	}
	if !info.Mode().IsRegular() {
		return stamp{gone: true}, true
	}
	window := freshFor
	if info.ModTime().Nanosecond() == 0 {
		window = max(window, freshForSeconds)
	}
	return stamp{
		resolved: resolved, info: info, changed: changeTime(info),
		// The time can be ahead of this computer's, on a filesystem of another one.
		fresh: time.Since(info.ModTime()).Abs() < window,
	}, true
}

// lookAtFolder reads the names of a folder, because the time of a folder does not change on every
// filesystem, nor with every change that happens right after another.
func lookAtFolder(root *os.Root, resolved string) (stamp, bool) {
	f, _, err := openResolved(root, resolved, true)
	if err != nil {
		return unreadable(err)
	}
	defer f.Close()
	var s stamp
	var h maphash.Hash
	h.SetSeed(seed)
	for s.entries < maxScan {
		batch, err := f.ReadDir(1000)
		for _, d := range batch {
			h.Reset()
			h.WriteString(d.Name())
			// A name cannot have a slash, so this keeps the type apart from it.
			h.WriteByte('/')
			h.WriteString(d.Type().String())
			s.sum += h.Sum64()
		}
		s.entries += len(batch)
		if err == io.EOF {
			break
		}
		if err != nil {
			return unreadable(err)
		}
	}
	return s, true
}

// unreadable is what look returns after an error. On Windows, a file that another program has locked
// for a moment is not gone.
func unreadable(err error) (stamp, bool) {
	const sharingViolation, lockViolation = syscall.Errno(32), syscall.Errno(33)
	if runtime.GOOS == "windows" && (errors.Is(err, sharingViolation) || errors.Is(err, lockViolation)) {
		return stamp{}, false
	}
	return stamp{gone: true}, true
}
