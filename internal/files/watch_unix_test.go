//go:build !windows

package files

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWatchNothingOutside(t *testing.T) {
	base := t.TempDir()
	dir, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	write(t, dir, "src/a", "one")
	write(t, outside, "a", "one")
	link(t, dir, "file", "../outside/a")
	link(t, dir, "folder", "../outside")
	link(t, dir, "absolute", filepath.Join(outside, "a"))
	pollingEvery(t, 20*time.Millisecond, 10*time.Millisecond)
	_, r := startWatch(t, dir, []string{"folder"}, []string{"file", "absolute", "../outside/a", "folder/a", "src/a"})
	// src/a was just written, so it is reported once more.
	r.drain()

	write(t, outside, "a", "two, longer")
	write(t, outside, "b", "")
	r.quiet(t)

	// A folder is swapped for a link to one outside.
	do(t, os.Rename(filepath.Join(dir, "src"), filepath.Join(dir, "was")))
	link(t, dir, "src", "../outside")
	r.expect(t, gone("src/a"))
	r.drain()
	write(t, outside, "a", "three, longer")
	r.quiet(t)
}

func TestWatchLinks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "one", "1")
	write(t, dir, "two", "2")
	link(t, dir, "to", "one")
	pollingEvery(t, 20*time.Millisecond, 10*time.Millisecond)
	_, r := startWatch(t, dir, nil, []string{"to"})
	write(t, dir, "one", "longer")
	r.expect(t, file("to"))
	r.drain()
	do(t, os.Remove(filepath.Join(dir, "to")))
	link(t, dir, "to", "two")
	r.expect(t, file("to"))
}

func TestWatchPipes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a", "")
	write(t, dir, "src/b", "")
	pollingEvery(t, 20*time.Millisecond, 10*time.Millisecond)
	w, r := startWatch(t, dir, []string{"src"}, []string{"a"})
	do(t, os.Remove(filepath.Join(dir, "a")))
	do(t, syscall.Mkfifo(filepath.Join(dir, "a"), 0o600))
	do(t, os.RemoveAll(filepath.Join(dir, "src")))
	do(t, syscall.Mkfifo(filepath.Join(dir, "src"), 0o600))
	r.expect(t, gone("a"), goneFolder("src"))
	quickly(t, w.Stop)
}
