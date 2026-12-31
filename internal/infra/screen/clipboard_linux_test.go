package screen

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"foxterm/internal/domain/screen"
)

// setUpAndOpen returns the screen of a user who has set it up.
func setUpAndOpen(t *testing.T, d *fakeDesktop) (*system, screen.Capture) {
	t.Helper()
	s := d.system()
	if _, err := s.SetUp(t.Context()); err != nil {
		t.Fatal(err)
	}
	c, err := s.Open(t.Context(), screen.Monitor, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	go func() {
		for range c.Pictures() {
		}
	}()
	return s, c
}

func TestClipboardOfDesktop(t *testing.T) {
	d := newDesktop(t)
	s, c := setUpAndOpen(t, d)
	if !s.Status(t.Context()).Clipboard {
		t.Error("the status does not say that the clipboard is allowed")
	}
	b := c.Clipboard()
	if b == nil {
		t.Fatal("there is no clipboard")
	}
	told := make(chan []screen.ClipKind, 10)
	b.Watch(func(kinds []screen.ClipKind) { told <- kinds })
	next := func() []screen.ClipKind {
		t.Helper()
		select {
		case kinds := <-told:
			return kinds
		case <-time.After(5 * time.Second):
			t.Fatal("nothing was told")
			return nil
		}
	}

	d.owner(nil, false) // one copy can come with this first
	d.emptied()
	d.copy(map[string][]byte{"text/plain": []byte("old"), "text/plain;charset=utf-8": []byte("héllo"), "text/html": []byte("<b>")})
	if got := next(); !slices.Equal(got, []screen.ClipKind{screen.ClipText}) {
		t.Errorf("%q", got)
	}
	if got, err := b.Read(t.Context(), screen.ClipText); err != nil || string(got) != "héllo" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := b.Read(t.Context(), screen.ClipImage); !errors.Is(err, screen.ErrClipGone) {
		t.Error(err)
	}
	d.copy(map[string][]byte{"text/uri-list": []byte("file:///tmp/a\r\n"), "text/plain": []byte("/tmp/a")})
	if got := next(); !slices.Equal(got, []screen.ClipKind{screen.ClipFiles}) {
		t.Errorf("%q", got)
	}
	d.copy(map[string][]byte{"text/uri-list": []byte("https://example.com/\r\n"), "text/plain": []byte("https://example.com/")})
	if got := next(); !slices.Equal(got, []screen.ClipKind{screen.ClipText}) {
		t.Errorf("%q", got)
	}
	d.copy(map[string][]byte{"text/plain": make([]byte, screen.ClipText.Max()+1)})
	next()
	if _, err := b.Read(t.Context(), screen.ClipText); !errors.Is(err, screen.ErrClipTooLarge) {
		t.Error(err)
	}

	// What is offered is given when a program asks, and is not told as something that was copied.
	image := bytes.Repeat([]byte{1, 2, 3}, 1<<20)
	if err := b.Offer([]screen.ClipKind{screen.ClipText, screen.ClipImage}, func(_ context.Context, k screen.ClipKind) ([]byte, error) {
		if k == screen.ClipImage {
			return image, nil
		}
		return nil, errors.New("lost")
	}); err != nil {
		t.Fatal(err)
	}
	if got := <-d.paste("image/png"); !bytes.Equal(got, image) {
		t.Errorf("%d bytes were pasted", len(got))
	}
	for _, mime := range []string{"text/plain;charset=utf-8", "text/html"} {
		if got := <-d.paste(mime); len(got) != 0 {
			t.Errorf("%s: %q", mime, got)
		}
	}
	if err := b.Offer(nil, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is taken back", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.offered != nil && len(d.offered) == 0 })
	select {
	case kinds := <-told:
		t.Errorf("told %q", kinds)
	case <-time.After(3 * clipSettle):
	}
	// Taking back must not remove what another program has copied since.
	d.copy(map[string][]byte{"text/plain": []byte("mine")})
	next()
	if err := b.Offer(nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := b.Read(t.Context(), screen.ClipText); err != nil || string(got) != "mine" {
		t.Errorf("%q %v", got, err)
	}
}

// The portal does not wait long until it is asked for the pipe.
func TestClipboardTakesThePipeFirst(t *testing.T) {
	d := newDesktop(t)
	_, c := setUpAndOpen(t, d)
	give := make(chan struct{})
	if err := c.Clipboard().Offer([]screen.ClipKind{screen.ClipFiles}, func(context.Context, screen.ClipKind) ([]byte, error) {
		<-give
		return []byte("file:///x\r\n"), nil
	}); err != nil {
		t.Fatal(err)
	}
	got := d.paste("text/uri-list")
	eventually(t, "the pipe", func() bool { return d.did("write") })
	close(give)
	if data := <-got; string(data) != "file:///x\r\n" {
		t.Errorf("%q", data)
	}
}

func TestClipboardEndsWithCapture(t *testing.T) {
	d := newDesktop(t)
	_, c := setUpAndOpen(t, d)
	ended := make(chan struct{})
	if err := c.Clipboard().Offer([]screen.ClipKind{screen.ClipText}, func(ctx context.Context, _ screen.ClipKind) ([]byte, error) {
		<-ctx.Done()
		close(ended)
		return nil, ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	d.paste("text/plain")
	eventually(t, "the pipe", func() bool { return d.did("write") })
	c.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("something still waits for the contents")
	}
}

// A screen that was set up before there was a clipboard still opens, and its token is not risked.
func TestClipboardNotAllowed(t *testing.T) {
	d := newDesktop(t)
	d.set(func() { d.clipboard = false })
	s, c := setUpAndOpen(t, d)
	if c.Clipboard() != nil || s.Status(t.Context()).Clipboard {
		t.Error("the user has not allowed the clipboard")
	}
	c.Close()

	d = newDesktop(t)
	s = d.system()
	if err := os.MkdirAll(s.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.folder, tokenFile), []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := s.Open(t.Context(), screen.Monitor, false)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if d.did("clipboard") || c.Clipboard() != nil {
		t.Error("the clipboard was asked for with a token from before")
	}
	if s.token() != "token-1" {
		t.Error("the token was lost")
	}

	// Setting it up again allows it, and forgetting takes that back.
	if _, err := s.SetUp(t.Context()); err != nil || !s.clipboard() {
		t.Error(err, s.clipboard())
	}
	if err := s.Forget(); err != nil || s.clipboard() {
		t.Error(err, s.clipboard())
	}
}

func TestNoClipboardOfWindow(t *testing.T) {
	d := newDesktop(t)
	c, err := d.system().Open(t.Context(), screen.Window, true)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if d.did("clipboard") || c.Clipboard() != nil {
		t.Error("a window comes with the clipboard of the whole desktop")
	}
}
