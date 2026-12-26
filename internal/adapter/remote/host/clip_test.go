package host

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/screen"
	"foxterm/internal/infra/screen/screentest"
)

func newClipApp(t *testing.T) (*app, *screentest.System, *screentest.Clipboard) {
	a, system := newScreenApp(t)
	board := &screentest.Clipboard{}
	system.AllowClipboard(board)
	return a, system, board
}

// controller is a device that has control and can copy and paste.
func (a *app) controller(name string) (*device, access.Device) {
	a.t.Helper()
	d, info := a.watcher(name)
	d.withStreams(api.ScreenClipWindow, api.ScreenClipClose)
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	return d, info
}

func (d *device) offerClip(n int, kinds ...string) {
	d.t.Helper()
	d.must(api.ScreenClipOffer, api.ScreenClipArgs{Offer: n, Kinds: kinds}, nil)
}

func (d *device) wanted() (w api.ScreenClipWantedOf) {
	d.t.Helper()
	eventually(d.t, "the host asks", func() bool { return d.lastEvent(api.ScreenClipWanted, &w) })
	return w
}

// openClip opens a stream, and takes the number back if it is refused.
func (d *device) openClip(args api.ScreenClipOpenArgs) (uint32, *api.Error) {
	d.t.Helper()
	var answer <-chan api.Message
	id, err := d.mux.Load().Open(func(id uint32) (err error) {
		args.Stream = id
		answer, err = d.send(time.Now(), api.ScreenClipOpen, args)
		return err
	})
	if err != nil {
		d.t.Fatal(err)
	}
	if err := d.await(api.ScreenClipOpen, answer, nil); err != nil {
		_ = d.mux.Load().Drop(id)
		return id, err
	}
	return id, nil
}

type pasted struct {
	data []byte
	err  error
}

func paste(t *testing.T, b *screentest.Clipboard, kind screen.ClipKind) <-chan pasted {
	out := make(chan pasted, 1)
	go func() {
		data, err := b.Paste(t.Context(), kind)
		out <- pasted{data, err}
	}()
	return out
}

func soon(t *testing.T, got <-chan pasted) pasted {
	t.Helper()
	select {
	case p := <-got:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was pasted, and no error either")
		return pasted{}
	}
}

func TestClipFromDevice(t *testing.T) {
	a, _, board := newClipApp(t)
	d, _ := a.controller("Laptop")
	d.offerClip(1, "text", "image", "something-new")
	if got := board.Has(); !slices.Equal(got, []screen.ClipKind{screen.ClipText, screen.ClipImage}) {
		t.Errorf("%q", got)
	}
	d.mu.Lock()
	early := slices.ContainsFunc(d.events, func(m api.Message) bool { return m.Event == api.ScreenClipWanted })
	d.mu.Unlock()
	if early {
		t.Error("the host asks before anybody wants it")
	}
	// Two programs that want the same get it from one transfer, and so does a later one.
	first, second := paste(t, board, screen.ClipImage), paste(t, board, screen.ClipImage)
	image := bytes.Repeat([]byte("png"), 1<<20)
	w := d.wanted()
	if w.Kind != "image" || w.Offer != 1 {
		t.Errorf("%+v", w)
	}
	id, err := d.openClip(api.ScreenClipOpenArgs{Ask: w.Ask})
	if err != nil {
		t.Fatal(err)
	}
	if !wire.GiveAll(d.mux.Load(), id, bytes.NewReader(image)) {
		t.Error("the host has not taken it")
	}
	for _, got := range []<-chan pasted{first, second, paste(t, board, screen.ClipImage)} {
		if p := soon(t, got); p.err != nil || !bytes.Equal(p.data, image) {
			t.Error(len(p.data), p.err)
		}
	}
	if d.wanted() != w {
		t.Error("the host asked again")
	}
	eventually(t, "the log", func() bool {
		return slices.Contains(screenLog(a), "screen-clipboard=ok: image from the device, 3145728 bytes Laptop")
	})

	// A number that was answered cannot be used again.
	if _, err := d.openClip(api.ScreenClipOpenArgs{Ask: w.Ask}); err == nil || err.Code != api.ScreenClipGone {
		t.Errorf("%+v", err)
	}
	// After something newer, the old one is gone.
	old := paste(t, board, screen.ClipText)
	eventually(t, "the host asks for the text", func() bool { return d.wanted().Kind == "text" })
	ask := d.wanted().Ask
	d.offerClip(2, "text")
	d.offerClip(1, "image") // from before, so it is ignored
	if got := board.Has(); !slices.Equal(got, []screen.ClipKind{screen.ClipText}) {
		t.Errorf("%q", got)
	}
	d.must(api.ScreenClipRefuse, api.ScreenClipAskArgs{Ask: ask}, nil)
	if p := soon(t, old); p.err == nil {
		t.Errorf("%q", p.data)
	}
	// It can be asked for again after that has failed.
	again := paste(t, board, screen.ClipText)
	eventually(t, "the host asks again", func() bool { return d.wanted().Ask != ask })
	id, err = d.openClip(api.ScreenClipOpenArgs{Ask: d.wanted().Ask})
	if err != nil {
		t.Fatal(err)
	}
	wire.GiveAll(d.mux.Load(), id, strings.NewReader("new"))
	if p := soon(t, again); string(p.data) != "new" || p.err != nil {
		t.Errorf("%q %v", p.data, p.err)
	}

	// What the device does not give away cannot be pasted, and neither can what it had before.
	d.offerClip(3)
	if p := soon(t, paste(t, board, screen.ClipText)); p.err == nil {
		t.Errorf("%q", p.data)
	}
}

func TestClipTooLarge(t *testing.T) {
	a, _, board := newClipApp(t)
	d, _ := a.controller("Laptop")
	d.offerClip(1, "text")
	got := paste(t, board, screen.ClipText)
	id, err := d.openClip(api.ScreenClipOpenArgs{Ask: d.wanted().Ask})
	if err != nil {
		t.Fatal(err)
	}
	wire.GiveAll(d.mux.Load(), id, bytes.NewReader(make([]byte, screen.ClipText.Max()+1)))
	if p := soon(t, got); p.err == nil {
		t.Error(len(p.data), "bytes were taken")
	}
	// And the other way.
	board.CopyText(strings.Repeat("x", screen.ClipText.Max()+1))
	var news api.ScreenClipCopiedOf
	eventually(t, "the copy", func() bool { return d.lastEvent(api.ScreenClipCopied, &news) })
	if _, err := d.openClip(api.ScreenClipOpenArgs{Offer: news.Offer, Kind: "text"}); err == nil || err.Message != screen.ErrClipTooLarge.Error() {
		t.Errorf("%+v", err)
	}
}

func TestClipToDevice(t *testing.T) {
	a, _, board := newClipApp(t)
	board.CopyText("from before")
	other, _ := a.watcher("Tablet")
	other.withStreams(api.ScreenClipWindow, api.ScreenClipClose)
	other.openScreen()
	d, _ := a.controller("Laptop")
	d.offerClip(7, "text")
	board.CopyText("hello")
	var news api.ScreenClipCopiedOf
	eventually(t, "the copy", func() bool { return d.lastEvent(api.ScreenClipCopied, &news) })
	if news.Offer != 1 || news.After != 7 || !slices.Equal(news.Kinds, []string{"text"}) {
		t.Errorf("%+v", news)
	}
	id, err := d.openClip(api.ScreenClipOpenArgs{Offer: 1, Kind: "text"})
	if err != nil {
		t.Fatal(err)
	}
	if data, err := wire.TakeAll(d.mux.Load(), id, 100); err != nil || string(data) != "hello" {
		t.Errorf("%q %v", data, err)
	}
	for _, args := range []api.ScreenClipOpenArgs{{Offer: 1, Kind: "image"}, {Offer: 2, Kind: "text"}, {Offer: 0, Kind: "text"}, {Ask: 99}} {
		if _, err := d.openClip(args); err == nil || err.Code != api.ScreenClipGone {
			t.Errorf("%+v: %+v", args, err)
		}
	}
	// Who only watches gets nothing, and changes nothing.
	if other.lastEvent(api.ScreenClipCopied, &news) {
		t.Error("another device was told")
	}
	if _, err := other.openClip(api.ScreenClipOpenArgs{Offer: 1, Kind: "text"}); err == nil || err.Code != api.ScreenClipGone {
		t.Errorf("%+v", err)
	}
	other.offerClip(1, "image")
	if board.Offered() {
		t.Error("a device without control has changed the clipboard")
	}
	// Files are only for a host that can copy them.
	board.Copy(map[screen.ClipKind][]byte{screen.ClipFiles: []byte("file:///x\r\n")})
	board.CopyText("next")
	eventually(t, "the next copy", func() bool { return d.lastEvent(api.ScreenClipCopied, &news) && news.Offer == 3 })
}

// Whatever ends control ends what is on its way too, and takes back what the device has offered.
func TestClipEndsWithControl(t *testing.T) {
	for name, end := range map[string]func(*app, *device, access.Device){
		"given up":      func(a *app, d *device, _ access.Device) { d.must(api.ScreenControl, api.ScreenControlArgs{}, nil) },
		"taken back":    func(a *app, _ *device, _ access.Device) { a.server.screens.loseControl(nil, access.Event{}) },
		"stopped":       func(a *app, _ *device, _ access.Device) { _ = a.server.screens.stop() },
		"turned off":    func(a *app, _ *device, _ access.Device) { _ = a.server.screens.setClipboard(false) },
		"disconnected":  func(_ *app, d *device, _ access.Device) { d.raw.Close() },
		"removed":       func(a *app, _ *device, i access.Device) { _ = a.server.Remove(i.ID) },
		"taken by else": func(a *app, _ *device, _ access.Device) { a.controller("Tablet") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, _, board := newClipApp(t)
			d, info := a.controller("Laptop")
			d.offerClip(1, "text", "image")
			waits := paste(t, board, screen.ClipImage)
			ask := d.wanted().Ask
			id, err := d.openClip(api.ScreenClipOpenArgs{Ask: ask})
			if err != nil {
				t.Fatal(err)
			}
			r := wire.Written(func(w io.Writer) error {
				_, _ = w.Write(make([]byte, 1000))
				<-t.Context().Done()
				return errors.New("never")
			})
			d.mux.Load().Start(id, wire.Give(r))
			unasked := paste(t, board, screen.ClipText)
			eventually(t, "the second request", func() bool { return d.wanted().Ask != ask })
			start := time.Now()
			end(a, d, info)
			for _, got := range []<-chan pasted{waits, unasked} {
				if p := soon(t, got); p.err == nil {
					t.Errorf("%d bytes", len(p.data))
				}
			}
			if d := time.Since(start); d > time.Second {
				t.Error("it took", d)
			}
			if name != "stopped" { // then the desktop ends it
				eventually(t, "the offer is taken back", func() bool { return !board.Offered() })
			}
			board.CopyText("later")
			var news api.ScreenClipCopiedOf
			time.Sleep(50 * time.Millisecond)
			if d.lastEvent(api.ScreenClipCopied, &news) {
				t.Error("the device still hears about the clipboard")
			}
		})
	}
}

func TestClipState(t *testing.T) {
	a, system, board := newClipApp(t)
	d, _ := a.watcher("Laptop")
	if s := d.openScreen(); s.Clipboard != api.ClipOn {
		t.Error(s.Clipboard)
	}
	state := func(want string) {
		t.Helper()
		var s api.ScreenState
		eventually(t, "the state "+want, func() bool { return d.lastEvent(api.ScreenChanged, &s) && s.Clipboard == want })
	}
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	if err := a.server.screens.setClipboard(false); err != nil {
		t.Fatal(err)
	}
	state(api.ClipOff)
	d.offerClip(1, "text")
	if board.Offered() {
		t.Error("the clipboard is off")
	}
	// It stays off after sharing was stopped and allowed again.
	if err := errors.Join(a.access.SetScreenStopped(true), a.access.SetScreenStopped(false)); err != nil || a.access.ScreenClipboard() {
		t.Error(err, "the clipboard is on again")
	}
	if err := a.server.screens.setClipboard(true); err != nil {
		t.Fatal(err)
	}
	state(api.ClipOn)
	d.offerClip(1, "text")
	if !board.Offered() {
		t.Error("the clipboard is not on again")
	}

	// Nothing goes in or out while the screen is locked.
	system.SetLocked(true)
	d.offerClip(2, "image")
	if slices.Contains(board.Has(), screen.ClipImage) {
		t.Error("the clipboard of a locked computer was changed")
	}
	board.CopyText("locked")
	var news api.ScreenClipCopiedOf
	time.Sleep(50 * time.Millisecond)
	if d.lastEvent(api.ScreenClipCopied, &news) {
		t.Error("a locked computer tells about its clipboard")
	}
	system.SetLocked(false)

	if err := a.server.screens.start(t.Context(), screen.Window); err != nil {
		t.Fatal(err)
	}
	state("")
	system.AllowClipboard(nil)
	if err := a.server.screens.start(t.Context(), screen.Monitor); err != nil {
		t.Fatal(err)
	}
	state(api.ClipNotAllowed)
}

// A client from before does not get events that it does not know.
func TestClipOfOldClient(t *testing.T) {
	a, _, board := newClipApp(t)
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Old"); err != nil {
		t.Fatal(err)
	}
	hello := api.ScreenHello("client-1")
	hello.Features = slices.DeleteFunc(hello.Features, func(f string) bool { return f == api.FeatureScreenClipboard })
	d := a.connectAs(key, hello)
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	board.CopyText("x")
	time.Sleep(50 * time.Millisecond)
	var news api.ScreenClipCopiedOf
	if d.lastEvent(api.ScreenClipCopied, &news) {
		t.Error("it was told")
	}
}

// After the video has stopped, the screen is opened again, and what the device has copied is still there.
func TestClipAfterRestart(t *testing.T) {
	a, system, board := newClipApp(t)
	d, _ := a.controller("Laptop")
	d.offerClip(1, "text")
	system.Last().End(screen.ErrStopped)
	eventually(t, "another capture", func() bool { return len(system.Captures()) == 2 && board.Offers() == 2 })
	got := paste(t, board, screen.ClipText)
	id, err := d.openClip(api.ScreenClipOpenArgs{Ask: d.wanted().Ask})
	if err != nil {
		t.Fatal(err)
	}
	wire.GiveAll(d.mux.Load(), id, strings.NewReader("still"))
	if p := soon(t, got); string(p.data) != "still" || p.err != nil {
		t.Errorf("%q %v", p.data, p.err)
	}
}

// A key comes after what was copied before it, however fast.
func TestClipBeforeKey(t *testing.T) {
	a, _, board := newClipApp(t)
	d, _ := a.controller("Laptop")
	var mu sync.Mutex
	var there [][]screen.ClipKind
	board.OnPaste(func(kinds []screen.ClipKind) { mu.Lock(); there = append(there, kinds); mu.Unlock() })
	const times = 100
	for i := range times {
		kind := []string{"text", "image"}[i%2]
		now := time.Now().UnixMilli()
		_ = d.w.JSON(api.Request{Op: api.ScreenClipOffer, At: now, Args: marshal(api.ScreenClipArgs{Offer: i + 1, Kinds: []string{kind}})})
		_ = d.w.JSON(api.Request{Op: api.ScreenInput, At: now, Args: marshal(inputs(api.ScreenInputOne{Kind: "key", Key: "KeyV", Down: true}))})
	}
	eventually(t, "all keys", func() bool { mu.Lock(); defer mu.Unlock(); return len(there) == times })
	for i, kinds := range there {
		if want := []screen.ClipKind{screen.ClipText, screen.ClipImage}[i%2]; !slices.Equal(kinds, []screen.ClipKind{want}) {
			t.Fatalf("key %d has pasted %q", i, kinds)
		}
	}
}

// What the owner has decided is there after the app was started again.
func TestClipboardChoiceIsKept(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	a := newAppScreen(t, folder, "", screentest.New())
	if !a.access.ScreenClipboard() {
		t.Error("it is not on from the start")
	}
	if err := a.server.screens.setClipboard(false); err != nil {
		t.Fatal(err)
	}
	if b := newAppScreen(t, folder, "", screentest.New()); b.access.ScreenClipboard() || b.access.ScreenStopped() {
		t.Error("the choice was lost")
	}
}

var _ screen.Clipboard = (*screentest.Clipboard)(nil)
