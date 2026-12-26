package browser

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// panelConn is the connection of a panel, as the page of the app would use it.
type panelConn struct {
	t         *testing.T
	in        chan []byte
	closed    chan struct{}
	once      sync.Once
	served    chan struct{}
	mu        sync.Mutex
	state     panelState
	news      []panelNews
	pictures  int
	last      []byte
	lastAt    time.Time
	noAck     bool
	onPicture func(jpg []byte)
}

func (c *panelConn) Send(data []byte) error {
	select {
	case <-c.closed:
		return errors.New("closed")
	default:
	}
	switch data[0] {
	case panelText:
		c.mu.Lock()
		defer c.mu.Unlock()
		var news panelNews
		if err := json.Unmarshal(data[1:], &news); err != nil {
			c.t.Errorf("a message that is not JSON: %v", err)
		}
		if news.Type == "state" {
			c.state = panelState{}
			_ = json.Unmarshal(data[1:], &c.state)
		} else {
			c.news = append(c.news, news)
		}
	case panelPicture:
		binary.BigEndian.Uint32(data[1:])
		jpg := slices.Clone(data[5:])
		if len(jpg) < 3 || jpg[0] != 0xff || jpg[1] != 0xd8 {
			c.t.Error("a picture that is not a JPEG")
		}
		c.mu.Lock()
		c.pictures++
		c.last, c.lastAt = jpg, time.Now()
		ack, on := !c.noAck, c.onPicture
		c.mu.Unlock()
		if on != nil {
			on(jpg)
		}
		if ack {
			c.say(map[string]any{"type": "ack"})
		}
	default:
		c.t.Errorf("a message of kind %d", data[0])
	}
	return nil
}

func (c *panelConn) Receive() ([]byte, error) {
	select {
	case data := <-c.in:
		return data, nil
	case <-c.closed:
		return nil, errors.New("closed")
	}
}

func (c *panelConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *panelConn) say(message map[string]any) {
	data, err := json.Marshal(message)
	if err != nil {
		c.t.Error(err)
	}
	select {
	case c.in <- data:
	case <-c.closed:
	case <-time.After(10 * time.Second):
		c.t.Error("the panel does not read")
	}
}

func (c *panelConn) now() panelState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// heard returns the text of the last message of a type.
func (c *panelConn) heard(kind string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, news := range slices.Backward(c.news) {
		if news.Type == kind {
			return news.Text
		}
	}
	return ""
}

func (c *panelConn) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pictures
}

// end closes the connection, and waits for the bridge to be done with it.
func (c *panelConn) end() {
	_ = c.Close()
	select {
	case <-c.served:
	case <-time.After(30 * time.Second):
		c.t.Fatal("the panel did not end")
	}
}

func connectPanel(t *testing.T, b *Bridge) *panelConn {
	t.Helper()
	c := &panelConn{t: t, in: make(chan []byte, 64), closed: make(chan struct{}), served: make(chan struct{})}
	go func() {
		defer close(c.served)
		b.ServeView(c)
	}()
	t.Cleanup(c.end)
	return c
}

func (c *panelConn) open(profile string) {
	c.say(map[string]any{"type": "open", "profile": profile, "width": 800, "height": 600})
}

func running(b *Bridge, profile string) *controlled {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.browsers[profile]
}

func shownBy(t *testing.T, b *Bridge, profile string) *controlled {
	t.Helper()
	var c *controlled
	eventually(t, "the browser of the panel runs", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		c = b.browsers[profile]
		return c != nil && c.panel != nil
	})
	return c
}

func ended(t *testing.T, c *controlled) {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the browser did not end")
	}
}

func alive(t *testing.T, c *controlled) {
	t.Helper()
	// Closing is started right away, if at all.
	time.Sleep(200 * time.Millisecond)
	if c.ending() {
		t.Fatal("the browser is ending")
	}
}

func TestPanelBrowserOfAPersonalProfile(t *testing.T) {
	f := newFake(t)
	f.sites = newBanList([]string{"banned.test"}, false, nil)
	mine := create(t, f.p, "Mine", browser.Personal)
	panel := connectPanel(t, f.bridge)
	panel.open(mine.ID)
	c := shownBy(t, f.bridge, mine.ID)
	if !c.private || !c.headless {
		t.Error("the browser is not private and without a window")
	}
	log := f.received()
	// The list of refused sites is for agents only, and nothing has to listen for it.
	if !strings.Contains(log, `"--headless"`) || strings.Contains(log, "--proxy-pac-url") {
		t.Errorf("arguments: %.600s", log)
	}
	f.bridge.mu.Lock()
	listening := f.bridge.server != nil
	f.bridge.mu.Unlock()
	if listening {
		t.Error("a port is open")
	}
	if p, _ := f.p.Get(mine.ID); !p.OpenedAsPersonal {
		t.Error("the profile is not recorded as a personal one")
	}
	if got := f.bridge.Controlled(); len(got) != 0 {
		t.Errorf("agents control %v", got)
	}
	if err := f.p.Delete(mine.ID); !errors.Is(err, browser.ErrInUse) {
		t.Errorf("delete while the panel shows it: %v", err)
	}
	panel.say(map[string]any{"type": "close"})
	ended(t, c)
	if used, err := f.p.InUse(mine.ID); err != nil || used {
		t.Errorf("still in use: %v %v", used, err)
	}
}

func TestPanelSharesTheBrowserOfAgents(t *testing.T) {
	f := newFake(t)
	f.sites = newBanList([]string{"banned.test"}, false, nil)
	panel := connectPanel(t, f.bridge)
	panel.open(f.profile.ID)
	c := shownBy(t, f.bridge, f.profile.ID)
	// Agents can connect to it later, so it has the list, and has shown that it uses it.
	if c.private || !strings.Contains(f.received(), "--proxy-pac-url") || !strings.Contains(f.received(), checkDomain) {
		t.Fatal("the browser of a profile for agents has no list of refused sites")
	}
	s := f.open("shop/api")
	agent := dial(t, s)
	if failed := failure(agent.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}
	if running(f.bridge, f.profile.ID) != c || strings.Count(f.received(), `"args"`) != 1 {
		t.Fatal("the agent did not get the browser of the panel")
	}
	eventually(t, "the panel knows of the agent", func() bool { return panel.now().Agent == "shop/api" && panel.now().Shared })
	// A window of the user would not be this browser, so there is nothing to warn about there.
	if got := f.bridge.Controlled(); len(got) != 0 {
		t.Errorf("agents control %v", got)
	}
	// A window cannot be opened without taking the browser from the agent.
	opened := false
	if err := f.bridge.UserOpens(f.profile.ID, func() error { opened = true; return nil }); err == nil || opened {
		t.Error("the browser of an agent was closed for a window")
	}
	// The panel lets go, and the session still has its browser.
	panel.say(map[string]any{"type": "close"})
	alive(t, c)
	panel.open(f.profile.ID)
	shownBy(t, f.bridge, f.profile.ID)
	s.Close()
	alive(t, c)
	panel.end()
	ended(t, c)
}

func TestPanelAndTheEndOfSessions(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	agent := dial(t, s)
	if failed := failure(agent.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}
	c := running(f.bridge, f.profile.ID)
	panel := connectPanel(t, f.bridge)
	panel.open(f.profile.ID)
	shownBy(t, f.bridge, f.profile.ID)
	if c.headless {
		t.Error("the browser of an agent is not the one of the panel")
	}
	// Stop ends the browser also while the panel shows it.
	f.bridge.Stop(f.profile.ID)
	ended(t, c)
	eventually(t, "the panel is told", func() bool { return panel.heard("closed") == "The browser was stopped." })
}

func TestPanelGivesWayToAWindow(t *testing.T) {
	f := newFake(t)
	panel := connectPanel(t, f.bridge)
	panel.open(f.profile.ID)
	c := shownBy(t, f.bridge, f.profile.ID)
	err := f.bridge.UserOpens(f.profile.ID, func() error {
		// The browser without a window is gone by now, so a new one gets the folder.
		if used, err := f.p.InUse(f.profile.ID); err != nil || used {
			t.Errorf("still in use: %v %v", used, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ended(t, c)
	eventually(t, "the panel is told", func() bool { return strings.Contains(panel.heard("closed"), "window") })
}

// A profile that only the panel shows has no window that the user could close before deleting it.
func TestDeletingAProfileThatThePanelShows(t *testing.T) {
	f := newFake(t)
	panel := connectPanel(t, f.bridge)
	panel.open(f.profile.ID)
	c := shownBy(t, f.bridge, f.profile.ID)
	if err := f.p.Delete(f.profile.ID); !errors.Is(err, browser.ErrInUse) {
		t.Fatalf("Delete while the panel shows it: %v", err)
	}
	// Not while an agent is using the browser.
	agent := dial(t, f.open("shop/api"))
	if failed := failure(agent.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}
	f.bridge.CloseShown(f.profile.ID)
	alive(t, c)
	agent.conn.CloseNow()
	eventually(t, "the agent is gone", func() bool { return len(f.bridge.Uses()) == 0 })
	f.bridge.CloseShown(f.profile.ID)
	ended(t, c)
	if err := f.p.Delete(f.profile.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the panel is told", func() bool { return strings.Contains(panel.heard("closed"), "delete") })
}

func TestNewPanelEndsTheOneBefore(t *testing.T) {
	f := newFake(t)
	first := connectPanel(t, f.bridge)
	first.open(f.profile.ID)
	shownBy(t, f.bridge, f.profile.ID)
	second := connectPanel(t, f.bridge)
	select {
	case <-first.served:
	case <-time.After(20 * time.Second):
		t.Fatal("the first panel goes on")
	}
	second.open(f.profile.ID)
	eventually(t, "the second panel has the browser", func() bool { return second.now().Profile == f.profile.ID })
	c := running(f.bridge, f.profile.ID)
	// Closing the bridge does not wait for the page.
	f.bridge.Close()
	ended(t, c)
	<-second.served
}

func TestPanelOfAProfileThatCannotStart(t *testing.T) {
	f := newFake(t)
	panel := connectPanel(t, f.bridge)
	panel.open("0000000000000000")
	eventually(t, "the panel is told", func() bool { return panel.heard("closed") == browser.ErrNoProfile.Error() })
	// Input without a browser goes nowhere.
	panel.say(map[string]any{"type": "paste", "text": "x"})
	panel.say(map[string]any{"type": "navigate", "address": "https://example.com/"})
}

func TestPanelKeys(t *testing.T) {
	const alt, control, meta, shift = 1, 2, 4, 8
	for _, c := range []struct {
		name, key, code string
		modifiers       int
		sent            bool
		text            string
		commands        []string
	}{
		{"a letter", "a", "KeyA", 0, true, "a", nil},
		{"a capital", "A", "KeyA", shift, true, "A", nil},
		{"not in ASCII", "é", "", 0, true, "é", nil},
		{"Enter", "Enter", "Enter", 0, true, "\r", nil},
		{"an arrow", "ArrowLeft", "ArrowLeft", 0, true, "", nil},
		{"select all", "a", "KeyA", control, true, "", []string{"selectAll"}},
		{"AltGr", "@", "KeyQ", control | alt, true, "@", nil},
		{"Alt and a letter", "f", "KeyF", alt, true, "", nil},
		{"Control and Enter", "Enter", "Enter", control, true, "", nil},
		{"paste", "v", "KeyV", control, false, "", nil},
		{"paste with shift", "V", "KeyV", control | shift, false, "", nil},
		{"paste on macOS", "v", "KeyV", meta, false, "", nil},
		{"paste with another layout", "м", "KeyV", control, false, "", nil},
		{"the old paste", "Insert", "Insert", shift, false, "", nil},
		{"the Paste key", "Paste", "", 0, false, "", nil},
		{"a name that is too long", strings.Repeat("x", 33), "", 0, false, "", nil},
	} {
		got := keyInput(panelMessage{Event: "down", Key: c.key, Code: c.code, Modifiers: c.modifiers})
		if (got != nil) != c.sent {
			t.Errorf("%s: %v", c.name, got)
			continue
		}
		if got == nil {
			continue
		}
		text, _ := got["text"].(string)
		commands, _ := got["commands"].([]string)
		if text != c.text || !slices.Equal(commands, c.commands) || (got["type"] == "keyDown") != (c.text != "") {
			t.Errorf("%s: %v", c.name, got)
		}
		up := keyInput(panelMessage{Event: "up", Key: c.key, Code: c.code, Modifiers: c.modifiers})
		if up["type"] != "keyUp" || up["text"] != nil || up["commands"] != nil {
			t.Errorf("%s, up: %v", c.name, up)
		}
	}
	// Whatever the page of the app sends, only these parameters reach the browser: none of them runs an
	// editing command such as paste.
	var m panelMessage
	if err := json.Unmarshal([]byte(`{"type":"key","event":"down","key":"b","commands":["paste"]}`), &m); err != nil {
		t.Fatal(err)
	}
	if got := keyInput(m); got["commands"] != nil {
		t.Errorf("commands of the page: %v", got)
	}
}

func TestPanelMouse(t *testing.T) {
	got := mouseInput(panelMessage{Event: "down", X: 100, Y: -5, Button: "left", Clicks: 9, Modifiers: 255, Buttons: 1}, 2, 2)
	want := map[string]any{"type": "mousePressed", "x": 200.0, "y": 0.0, "button": "left", "clickCount": 3, "modifiers": 15, "buttons": 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	wheel := mouseInput(panelMessage{Event: "wheel", DY: 1e9, Button: "any"}, 1, 1)
	if wheel["type"] != "mouseWheel" || wheel["deltaY"] != 10000.0 || wheel["button"] != "none" {
		t.Errorf("wheel: %v", wheel)
	}
	if mouseInput(panelMessage{Event: "drag"}, 1, 1) != nil {
		t.Error("an unknown event is sent")
	}
}

func TestPanelPictures(t *testing.T) {
	var jpg, other bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 40, 30))
	if err := jpeg.Encode(&jpg, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&other, img); err != nil {
		t.Fatal(err)
	}
	if data, w, h, ok := decodePicture(base64.StdEncoding.EncodeToString(jpg.Bytes())); !ok || w != 40 || h != 30 || !bytes.Equal(data, jpg.Bytes()) {
		t.Errorf("a JPEG: %d×%d %v", w, h, ok)
	}
	huge := slices.Clone(jpg.Bytes())
	// The size in the header of the frame.
	i := bytes.Index(huge, []byte{0xff, 0xc0})
	binary.BigEndian.PutUint16(huge[i+5:], 60000)
	for name, data := range map[string][]byte{
		"a PNG": other.Bytes(), "a page": []byte("<script>alert(1)</script>"), "nothing": nil,
		"the start of a JPEG": {0xff, 0xd8, 0xff}, "a huge picture": huge,
		"too many bytes": append(slices.Clone(jpg.Bytes()), make([]byte, maxPicture)...),
	} {
		if _, _, _, ok := decodePicture(base64.StdEncoding.EncodeToString(data)); ok {
			t.Errorf("%s passed", name)
		}
	}
	if _, _, _, ok := decodePicture("not base64!"); ok {
		t.Error("text passed")
	}
}

func TestClip(t *testing.T) {
	if got := clip("héllo", 2); got != "h" {
		t.Errorf("got %q", got)
	}
}
