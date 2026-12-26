package browser

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/jpeg"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The panel is a preview of the browser of a profile inside the window of the app. The window never
// loads the web page: the browser sends pictures of it over the debugging pipe, and FoxTerm passes them
// on, and takes the mouse and the keyboard of the user back to it. So a web page stays in the process of
// the browser, where it cannot call FoxTerm.
//
// What comes from the browser is not trusted. A picture is only passed on if it is a JPEG, and titles,
// addresses, and texts of dialogs are only ever text for the page of the app to show.
//
// The connection is a stream of Wails, which only the page of the app can open. Nothing else may be
// given one: who has it sees the pages of a profile, and can do in them what the user can.
//
// A panel shows the same running browser that agents use, so the user sees what an agent does. Without
// one, it starts a browser without a window. A profile that agents cannot use then gets no list of
// refused sites, which is for agents only.

// ViewConn is the connection of the panel: a stream of Wails.
type ViewConn interface {
	// Send must be safe to call from several goroutines, and fail once the connection has ended.
	Send([]byte) error
	Receive() ([]byte, error)
	Close() error
}

const (
	// The first byte of a message to the page says what follows: JSON, or the number of a picture in
	// four bytes and then the picture.
	panelText    = 0
	panelPicture = 1

	// pictureGap is the shortest time between two pictures, which limits them to about 30 a second.
	pictureGap = 33 * time.Millisecond
	// How long the page has to draw a picture, before the browser may send the next one anyway.
	pictureWait    = time.Second
	pictureQuality = 80
	maxPicture     = 8 << 20

	minPanel, maxPanelWidth, maxPanelHeight = 100, 2560, 1600

	// The largest message of the page that is read, and the longest text that is pasted or copied.
	maxPanelMessage = 1 << 20
	maxPasted       = 256 << 10
	maxTitle        = 300
	maxDialogText   = 500
	maxTabs         = 50
	maxInputs       = 512
	maxEvents       = 4096
	// How many bytes of news of the browser can wait: a page chooses how long its texts are.
	maxEventBytes = 16 << 20

	// How often the titles and addresses of the tabs are asked for: the browser does not tell of every
	// change of a title.
	tabsEvery = 500 * time.Millisecond

	// How long one input gets. A dialog of the page keeps the answer from coming.
	inputTimeout = 300 * time.Millisecond
)

// panelMessage is a message of the page of the app.
type panelMessage struct {
	Type string `json:"type"`
	// open
	Profile string `json:"profile"`
	// open and navigate
	Address string `json:"address"`
	// open and resize, in CSS pixels
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	// visible
	Visible bool `json:"visible"`
	// mouse and key: "down", "up", "move", or "wheel". X and Y are pixels of the last picture.
	Event  string  `json:"event"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	DX     float64 `json:"dx"`
	DY     float64 `json:"dy"`
	Button string  `json:"button"`
	// Buttons are those held, as MouseEvent.buttons, and Clicks as MouseEvent.detail.
	Buttons int `json:"buttons"`
	Clicks  int `json:"clicks"`
	// Modifiers are 1 for Alt, 2 for Control, 4 for Meta, and 8 for Shift.
	Modifiers int    `json:"modifiers"`
	Key       string `json:"key"`
	Code      string `json:"code"`
	KeyCode   int    `json:"keyCode"`
	Location  int    `json:"location"`
	Repeat    bool   `json:"repeat"`
	// paste
	Text string `json:"text"`
	// tab and closeTab
	Tab string `json:"tab"`
	// dialog
	Accept bool `json:"accept"`
}

type panelTab struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Address string `json:"address"`
}

type panelDialog struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// panelState is all that the page is told about the browser, whenever any of it changes.
type panelState struct {
	Type    string     `json:"type"` // "state"
	Profile string     `json:"profile"`
	Tabs    []panelTab `json:"tabs"`
	// Tab is the one that the pictures are of.
	Tab        string `json:"tab"`
	CanBack    bool   `json:"canBack"`
	CanForward bool   `json:"canForward"`
	Loading    bool   `json:"loading"`
	// Background means that the browser does not draw the tab, because another one is in front.
	Background bool `json:"background"`
	// Window means that the browser has a window of its own too.
	Window bool `json:"window"`
	// ForAgents means that agents can use this profile, so the list of refused sites holds. Shared
	// means that sessions of agents have used this browser and have not ended, and Agent names the one
	// that is connected at this moment.
	ForAgents bool         `json:"forAgents"`
	Shared    bool         `json:"shared"`
	Agent     string       `json:"agent"`
	Dialog    *panelDialog `json:"dialog"`
}

// panelNews is any other message to the page: "notice" says what did not work, "closed" that there is no
// browser any more and why, and "copied" has the selected text.
type panelNews struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type unacked struct {
	seq uint32
	id  int
}

// view is one connected panel. Its own goroutine changes the browser and the tab that it shows, two
// more pass on pictures and input, and the connection is read by the caller of ServeView.
type view struct {
	bridge *Bridge
	conn   ViewConn

	commands chan panelMessage
	frames   chan inbound
	poke     chan struct{} // news of the browser, or something to tell the page
	typed    chan struct{} // input waits
	done     chan struct{} // closed when the connection has ended
	wg       sync.WaitGroup

	mu sync.Mutex
	// browser is the one that is shown, session the session of the protocol for the tab target.
	browser         *controlled
	session, target string
	// casting means that the browser sends pictures of the tab.
	casting bool
	events  []inbound
	queued  int // the bytes of the events
	inputs  []panelMessage
	// The pictures that the browser still waits for, and when the next one may be asked for.
	waiting []unacked
	nextAck time.Time
	// The size of the last picture, and of the page in it, to tell where the user clicks.
	imageWidth, imageHeight, pageWidth, pageHeight float64

	// Only the goroutine of run uses these.
	profile          string
	width, height    int
	visible          bool
	tabs             []panelTab
	canBack, canNext bool
	loading          bool
	background       bool
	dialog           *panelDialog
	told             []byte
	// gone is that of the browser.
	gone <-chan struct{}
}

// ServeView runs the panel of a connection of the page of the app, until the connection ends. Only one
// panel is served at a time: a new one ends the one before.
func (b *Bridge) ServeView(conn ViewConn) {
	v := &view{
		bridge: b, conn: conn, visible: true,
		commands: make(chan panelMessage, 64), frames: make(chan inbound, 8),
		poke: make(chan struct{}, 1), typed: make(chan struct{}, 1), done: make(chan struct{}),
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = conn.Close()
		return
	}
	before := b.panel
	b.panel = v
	b.wg.Add(1)
	b.mu.Unlock()
	defer b.wg.Done()
	if before != nil {
		_ = before.conn.Close()
	}
	for _, work := range []func(){v.run, v.pictures, v.input} {
		v.wg.Add(1)
		go func() {
			defer v.wg.Done()
			work()
		}()
	}
	for {
		data, err := conn.Receive()
		if err != nil {
			break
		}
		var m panelMessage
		if len(data) > maxPanelMessage || json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.Type {
		case "ack":
			v.ack()
		case "mouse", "key", "paste", "copy":
			v.typing(m)
		default:
			select {
			case v.commands <- m:
			case <-v.done:
			}
		}
	}
	close(v.done)
	v.wg.Wait()
	b.mu.Lock()
	if b.panel == v {
		b.panel = nil
	}
	b.mu.Unlock()
}

// ViewWindow is told whether the window of the app can be seen. While it cannot, the panel gets no
// pictures.
func (b *Bridge) ViewWindow(open bool) {
	b.mu.Lock()
	changed := b.hidden == open
	b.hidden = !open
	panel := b.panel
	b.mu.Unlock()
	if changed && panel != nil {
		panel.wake()
	}
}

func (v *view) wake() {
	select {
	case v.poke <- struct{}{}:
	default:
	}
}

// fromBrowser takes a message of the browser. The reader of the pipe calls it, so it never waits, and
// never writes to the pipe.
func (v *view) fromBrowser(m inbound) {
	switch m.Method {
	case "Page.screencastFrame":
		v.mu.Lock()
		mine := m.SessionID == v.session
		v.mu.Unlock()
		if mine {
			select {
			case v.frames <- m:
			default:
			}
		}
		return
	case "Target.targetCreated", "Target.targetInfoChanged", "Target.targetDestroyed", "Target.detachedFromTarget",
		"Browser.downloadWillBegin":
		// Those of the sessions of agents are theirs.
		if m.SessionID != "" {
			return
		}
	case "Page.screencastVisibilityChanged", "Page.frameStartedLoading", "Page.frameStoppedLoading", "Page.frameNavigated",
		"Page.navigatedWithinDocument", "Page.javascriptDialogOpening", "Page.javascriptDialogClosed":
	default:
		return
	}
	v.mu.Lock()
	// Also not those of the sessions that agents and FoxTerm itself have for the same tabs.
	if m.SessionID != "" && m.SessionID != v.session || len(v.events) >= maxEvents || v.queued+len(m.Params) > maxEventBytes {
		v.mu.Unlock()
		return
	}
	v.events = append(v.events, m)
	v.queued += len(m.Params)
	v.mu.Unlock()
	v.wake()
}

func (v *view) run() {
	defer v.release()
	again := time.NewTicker(tabsEvery)
	defer again.Stop()
	for {
		select {
		case <-v.done:
			return
		case m := <-v.commands:
			v.command(m)
		case <-v.poke:
		case <-again.C:
			v.refreshTabs()
		case <-v.gone:
			v.lost()
		}
		v.mu.Lock()
		events := v.events
		v.events, v.queued = nil, 0
		v.mu.Unlock()
		for _, e := range events {
			v.event(e)
		}
		v.cast()
		v.report()
	}
}

func (v *view) send(message any) {
	data, err := json.Marshal(message)
	if err == nil {
		_ = v.conn.Send(append([]byte{panelText}, data...))
	}
}

func (v *view) notice(text string) { v.send(panelNews{Type: "notice", Text: text}) }

func (v *view) command(m panelMessage) {
	switch m.Type {
	case "open":
		var address string
		if m.Address != "" {
			parsed, err := ParseAddress(m.Address)
			if err != nil {
				v.notice(err.Error())
			}
			address = parsed
		}
		if c, _ := v.shown(); c != nil && m.Profile == v.profile && v.target != "" && !c.ending() {
			// The same browser stays, and the page is told of it again.
			v.resize(m.Width, m.Height)
			v.stopCast()
			v.told = nil
		} else {
			v.release()
			v.size(m.Width, m.Height)
			if err := v.acquire(m.Profile); err != nil {
				v.release()
				v.send(panelNews{Type: "closed", Text: err.Error()})
				return
			}
		}
		if address != "" {
			v.navigate(address)
		}
		return
	case "close":
		v.release()
		return
	case "visible":
		v.visible = m.Visible
		return
	case "resize":
		v.resize(m.Width, m.Height)
		return
	}
	c, session := v.shown()
	if c == nil || session == "" {
		return
	}
	switch m.Type {
	case "navigate":
		address, err := ParseAddress(m.Address)
		if err != nil {
			v.notice(err.Error())
			return
		}
		v.navigate(address)
	case "back":
		v.history(-1)
	case "forward":
		v.history(1)
	case "reload":
		c.post(session, "Page.reload", nil)
	case "stop":
		c.post(session, "Page.stopLoading", nil)
	case "tab":
		if v.index(m.Tab) >= 0 && m.Tab != v.target {
			v.attach(m.Tab, true)
		}
	case "closeTab":
		// Without its last tab, the browser has nothing left to show.
		if v.index(m.Tab) >= 0 && len(v.tabs) > 1 {
			c.post("", "Target.closeTarget", map[string]any{"targetId": m.Tab})
		}
	case "dialog":
		if v.dialog != nil {
			c.post(session, "Page.handleJavaScriptDialog", map[string]any{"accept": m.Accept})
		}
	}
}

func (v *view) shown() (*controlled, string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.browser, v.session
}

func (v *view) size(width, height float64) {
	v.width = int(min(max(width, minPanel), maxPanelWidth))
	v.height = int(min(max(height, minPanel), maxPanelHeight))
}

// resize changes the size of the panel, and of the pictures.
func (v *view) resize(width, height float64) {
	before := [2]int{v.width, v.height}
	v.size(width, height)
	if before != [2]int{v.width, v.height} {
		v.stopCast()
		v.emulate()
	}
}

// acquire shows the browser of the profile, and starts it without a window if it does not run.
func (v *view) acquire(profile string) error {
	b := v.bridge
	c, err := func() (*controlled, error) {
		b.connecting.Lock()
		defer b.connecting.Unlock()
		b.mu.Lock()
		closed, c := b.closed, b.browsers[profile]
		b.mu.Unlock()
		if closed {
			return nil, errBridgeClosed
		}
		if _, ok := b.config.Profiles.Get(profile); !ok {
			return nil, ErrNoProfile
		}
		if c != nil && c.ending() {
			c.close()
			<-c.done
			c = nil
		}
		if c == nil {
			var err error
			if c, err = b.launch(profile, true); errors.Is(err, ErrInUse) {
				return nil, errors.New("The browser of this profile is open in a window. Close its windows, then try again.")
			} else if err != nil {
				return nil, err
			}
		}
		b.mu.Lock()
		c.panel = v
		b.mu.Unlock()
		c.mu.Lock()
		c.viewer = v
		c.mu.Unlock()
		return c, nil
	}()
	if err != nil {
		return err
	}
	v.profile, v.gone = profile, c.gone
	v.mu.Lock()
	v.browser = c
	v.mu.Unlock()
	if c.headless {
		// The panel cannot show a download, and a page must not save files unseen.
		c.post("", "Browser.setDownloadBehavior", map[string]any{"behavior": "deny", "eventsEnabled": true})
	}
	for _, t := range pageTargets(c) {
		v.tab(t.TargetID, t.Title, t.URL)
	}
	// The first one that can be shown: a tab that FoxTerm has just closed can still be listed.
	for len(v.tabs) > 0 {
		v.attach(v.tabs[0].ID, false)
		if v.target != "" {
			return nil
		}
		v.tabs = v.tabs[1:]
	}
	// The new tab is followed when the browser tells of it.
	c.post("", "Target.createTarget", map[string]any{"url": "about:blank"})
	return nil
}

// refreshTabs asks for the titles and addresses of the tabs, while the user can see them.
func (v *view) refreshTabs() {
	v.mu.Lock()
	c, casting := v.browser, v.casting
	v.mu.Unlock()
	if c == nil || !casting {
		return
	}
	for _, t := range pageTargets(c) {
		if v.index(t.TargetID) >= 0 {
			v.tab(t.TargetID, t.Title, t.URL)
		}
	}
}

type titledTarget struct {
	targetInfo
	Title string `json:"title"`
}

// pageTargets returns the tabs of the browser.
func pageTargets(c *controlled) []titledTarget {
	result, err := c.call("", "Target.getTargets", nil, callTimeout)
	var targets struct {
		TargetInfos []titledTarget `json:"targetInfos"`
	}
	if err != nil || json.Unmarshal(result, &targets) != nil {
		return nil
	}
	return slices.DeleteFunc(targets.TargetInfos, func(t titledTarget) bool { return t.Type != "page" })
}

// release lets go of the browser. One that no agent session has, and in which the user has opened no
// window, is closed.
func (v *view) release() {
	v.mu.Lock()
	c, session := v.browser, v.session
	v.mu.Unlock()
	if c == nil {
		return
	}
	v.stopCast()
	if session != "" {
		c.post("", "Target.detachFromTarget", map[string]any{"sessionId": session})
	}
	v.forget()
	b := v.bridge
	b.connecting.Lock()
	defer b.connecting.Unlock()
	c.mu.Lock()
	if c.viewer == v {
		c.viewer = nil
	}
	c.mu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	if c.panel != v {
		return
	}
	c.panel = nil
	if len(c.users) == 0 && !c.opened && !b.closed {
		c.retire()
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			c.close()
		}()
	}
}

// forget drops everything about the browser that was shown.
func (v *view) forget() {
	v.mu.Lock()
	v.browser, v.session, v.target, v.casting = nil, "", "", false
	v.events, v.queued, v.inputs, v.waiting = nil, 0, nil, nil
	v.imageWidth, v.imageHeight, v.pageWidth, v.pageHeight = 0, 0, 0, 0
	v.mu.Unlock()
	v.profile, v.tabs, v.gone, v.dialog, v.told = "", nil, nil, nil, nil
	v.canBack, v.canNext, v.loading, v.background = false, false, false, false
}

// lost is what happens when the browser has ended.
func (v *view) lost() {
	v.mu.Lock()
	c := v.browser
	v.mu.Unlock()
	if c == nil {
		v.gone = nil
		return
	}
	v.bridge.mu.Lock()
	why := c.ended
	v.bridge.mu.Unlock()
	if why == "" {
		why = "The browser has ended."
	}
	v.forget()
	v.send(panelNews{Type: "closed", Text: why})
}

// endedText says why FoxTerm has closed a browser, to the user. why is what an agent is told.
func endedText(why string) string {
	switch why {
	case whyStopped:
		return "The browser was stopped."
	case whyRevoked:
		return "The browser was closed, because what agents may use has changed."
	}
	return ""
}

func (v *view) index(target string) int {
	return slices.IndexFunc(v.tabs, func(t panelTab) bool { return t.ID == target })
}

// tab adds a tab, or changes what is known of it.
func (v *view) tab(id, title, address string) {
	t := panelTab{ID: id, Title: clip(title, maxTitle), Address: clip(address, maxAddress)}
	if i := v.index(id); i >= 0 {
		v.tabs[i] = t
	} else if len(v.tabs) < maxTabs {
		v.tabs = append(v.tabs, t)
	}
}

// clip cuts a text of the browser to a length, at the end of a character.
func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// attach shows the tab of a target. front brings it to the front, which an agent can see.
func (v *view) attach(target string, front bool) {
	v.mu.Lock()
	c, session := v.browser, v.session
	v.mu.Unlock()
	if c == nil {
		return
	}
	v.stopCast()
	if session != "" {
		c.post("", "Target.detachFromTarget", map[string]any{"sessionId": session})
	}
	v.mu.Lock()
	v.session, v.target = "", ""
	v.imageWidth, v.imageHeight = 0, 0
	v.mu.Unlock()
	v.canBack, v.canNext, v.loading, v.background, v.dialog = false, false, false, false, nil
	result, err := c.call("", "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, callTimeout)
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err != nil || json.Unmarshal(result, &attached) != nil || attached.SessionID == "" {
		return
	}
	v.mu.Lock()
	v.session, v.target = attached.SessionID, target
	v.mu.Unlock()
	// A dialog that is open already keeps this from being answered.
	c.post(attached.SessionID, "Page.enable", nil)
	v.emulate()
	// Without a window, nothing else is disturbed, and only the tab in front is drawn.
	if front || c.headless {
		c.post("", "Target.activateTarget", map[string]any{"targetId": target})
	}
	v.refreshHistory()
}

// emulate makes the page as large as the panel. A browser with a window keeps the size of its window,
// and its pictures are made to fit.
func (v *view) emulate() {
	c, session := v.shown()
	if c == nil || session == "" || !c.headless {
		return
	}
	c.post(session, "Emulation.setDeviceMetricsOverride",
		map[string]any{"width": v.width, "height": v.height, "deviceScaleFactor": 1, "mobile": false})
}

// cast starts or stops the pictures, as the panel and the window can be seen or not.
func (v *view) cast() {
	v.bridge.mu.Lock()
	hidden := v.bridge.hidden
	v.bridge.mu.Unlock()
	if !v.visible || hidden {
		v.stopCast()
		return
	}
	v.mu.Lock()
	c, session, casting := v.browser, v.session, v.casting
	if c != nil && session != "" {
		v.casting = true
	}
	v.mu.Unlock()
	if c != nil && session != "" && !casting {
		c.post(session, "Page.startScreencast", map[string]any{
			"format": "jpeg", "quality": pictureQuality, "maxWidth": v.width, "maxHeight": v.height, "everyNthFrame": 1})
	}
}

func (v *view) stopCast() {
	v.mu.Lock()
	c, session, casting := v.browser, v.session, v.casting
	v.casting, v.waiting = false, nil
	v.mu.Unlock()
	if casting && c != nil {
		c.post(session, "Page.stopScreencast", nil)
	}
}

// navigate sends the tab to an address that ParseAddress has accepted.
func (v *view) navigate(address string) {
	c, session := v.shown()
	if c == nil || session == "" {
		return
	}
	// Aside, because the answer comes with that of the website.
	go func() {
		result, err := c.call(session, "Page.navigate", map[string]any{"url": address}, startTimeout)
		var answer struct {
			ErrorText string `json:"errorText"`
		}
		// A download that is refused stops the navigation too, and says so itself.
		if err == nil && json.Unmarshal(result, &answer) == nil && answer.ErrorText != "" && answer.ErrorText != "net::ERR_ABORTED" {
			v.notice("The page did not load: " + clip(answer.ErrorText, maxTitle))
		}
	}()
}

type historyEntry struct {
	ID int `json:"id"`
}

// entries returns the history of the tab, and the place in it.
func (v *view) entries() ([]historyEntry, int) {
	c, session := v.shown()
	if c == nil || session == "" || v.dialog != nil {
		return nil, 0
	}
	result, err := c.call(session, "Page.getNavigationHistory", nil, inputTimeout)
	var history struct {
		CurrentIndex int            `json:"currentIndex"`
		Entries      []historyEntry `json:"entries"`
	}
	if err != nil || json.Unmarshal(result, &history) != nil || history.CurrentIndex < 0 || history.CurrentIndex >= len(history.Entries) {
		return nil, 0
	}
	return history.Entries, history.CurrentIndex
}

func (v *view) refreshHistory() {
	entries, at := v.entries()
	v.canBack, v.canNext = at > 0, at < len(entries)-1
}

func (v *view) history(step int) {
	entries, at := v.entries()
	c, session := v.shown()
	if to := at + step; c != nil && to >= 0 && to < len(entries) {
		c.post(session, "Page.navigateToHistoryEntry", map[string]any{"entryId": entries[to].ID})
	}
}

// event is what one message of the browser changes.
func (v *view) event(m inbound) {
	var p struct {
		TargetInfo struct {
			targetInfo
			Title string `json:"title"`
		} `json:"targetInfo"`
		TargetID  string `json:"targetId"`
		SessionID string `json:"sessionId"`
		FrameID   string `json:"frameId"`
		Frame     struct {
			ParentID string `json:"parentId"`
		} `json:"frame"`
		Visible bool   `json:"visible"`
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	c, session := v.shown()
	if c == nil || json.Unmarshal(m.Params, &p) != nil || m.SessionID != "" && m.SessionID != session {
		return
	}
	switch m.Method {
	case "Target.targetCreated":
		if p.TargetInfo.Type == "page" && v.index(p.TargetInfo.TargetID) < 0 {
			v.tab(p.TargetInfo.TargetID, p.TargetInfo.Title, p.TargetInfo.URL)
			// A link or an agent has opened it, and the user wants to see it.
			if v.index(p.TargetInfo.TargetID) >= 0 {
				v.attach(p.TargetInfo.TargetID, false)
			}
		}
	case "Target.targetInfoChanged":
		if v.index(p.TargetInfo.TargetID) >= 0 {
			v.tab(p.TargetInfo.TargetID, p.TargetInfo.Title, p.TargetInfo.URL)
		}
	case "Target.targetDestroyed":
		i := v.index(p.TargetID)
		if i < 0 {
			return
		}
		v.tabs = slices.Delete(v.tabs, i, i+1)
		switch {
		case p.TargetID != v.target && v.target != "":
		case len(v.tabs) > 0:
			v.attach(v.tabs[max(i-1, 0)].ID, false)
		default:
			// Nothing is made in its place: the browser may be closing. Opening again makes a tab.
			v.mu.Lock()
			v.session, v.target, v.casting = "", "", false
			v.mu.Unlock()
		}
	case "Target.detachedFromTarget":
		if session != "" && p.SessionID == session {
			target := v.target
			v.mu.Lock()
			v.session, v.target, v.casting = "", "", false
			v.mu.Unlock()
			if v.index(target) >= 0 {
				v.attach(target, false)
			}
		}
	case "Browser.downloadWillBegin":
		if c.headless {
			v.notice("This page tried to download a file, which the panel cannot do. Use Open in window.")
		}
	case "Page.screencastVisibilityChanged":
		v.background = !p.Visible
	case "Page.frameStartedLoading":
		if p.FrameID == v.target {
			v.loading = true
		}
	case "Page.frameStoppedLoading":
		if p.FrameID == v.target {
			v.loading = false
			v.refreshHistory()
		}
	case "Page.frameNavigated":
		if p.Frame.ParentID == "" {
			v.refreshHistory()
		}
	case "Page.navigatedWithinDocument":
		if p.FrameID == v.target {
			v.refreshHistory()
		}
	case "Page.javascriptDialogOpening":
		v.dialog = &panelDialog{Kind: clip(p.Type, 32), Message: clip(p.Message, maxDialogText)}
	case "Page.javascriptDialogClosed":
		v.dialog = nil
	}
}

// report tells the page the state, if it has changed.
func (v *view) report() {
	c, _ := v.shown()
	if c == nil {
		return
	}
	state := panelState{
		Type: "state", Profile: v.profile, Tabs: v.tabs, Tab: v.target, CanBack: v.canBack, CanForward: v.canNext,
		Loading: v.loading, Background: v.background, Window: !c.headless, ForAgents: !c.private, Dialog: v.dialog,
	}
	if state.Tabs == nil {
		state.Tabs = []panelTab{}
	}
	v.bridge.mu.Lock()
	state.Shared = len(c.users) > 0
	c.mu.Lock()
	if c.client != nil {
		state.Agent = c.client.session.grant.holder
	}
	c.mu.Unlock()
	v.bridge.mu.Unlock()
	data, err := json.Marshal(state)
	if err != nil || bytes.Equal(data, v.told) {
		return
	}
	v.told = data
	_ = v.conn.Send(append([]byte{panelText}, data...))
}

// picture is a Page.screencastFrame.
type picture struct {
	Data     string `json:"data"`
	Metadata struct {
		DeviceWidth  float64 `json:"deviceWidth"`
		DeviceHeight float64 `json:"deviceHeight"`
	} `json:"metadata"`
	SessionID int `json:"sessionId"`
}

// decodePicture returns the picture of a frame, only if it is a JPEG of a sensible size.
func decodePicture(data string) (jpg []byte, width, height int, ok bool) {
	if base64.StdEncoding.DecodedLen(len(data)) > maxPicture {
		return nil, 0, 0, false
	}
	jpg, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, 0, 0, false
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 2*maxPanelWidth || config.Height > 2*maxPanelWidth {
		return nil, 0, 0, false
	}
	return jpg, config.Width, config.Height, true
}

// pictures passes the pictures of the browser on to the page.
func (v *view) pictures() {
	var seq uint32
	for {
		var m inbound
		select {
		case <-v.done:
			return
		case m = <-v.frames:
		}
		var p picture
		if json.Unmarshal(m.Params, &p) != nil {
			continue
		}
		jpg, width, height, ok := decodePicture(p.Data)
		seq++
		v.mu.Lock()
		current := v.casting && m.SessionID == v.session
		if current {
			v.waiting = append(v.waiting, unacked{seq: seq, id: p.SessionID})
			if ok {
				v.imageWidth, v.imageHeight = float64(width), float64(height)
				v.pageWidth, v.pageHeight = p.Metadata.DeviceWidth, p.Metadata.DeviceHeight
			}
		}
		v.mu.Unlock()
		switch {
		case !current:
			continue
		case !ok:
			v.ack()
			continue
		}
		message := make([]byte, 5, 5+len(jpg))
		message[0] = panelPicture
		binary.BigEndian.PutUint32(message[1:], seq)
		if v.conn.Send(append(message, jpg...)) != nil {
			continue
		}
		// A page that does not say that it has drawn it must not stop the pictures for good.
		waited := seq
		time.AfterFunc(pictureWait, func() { v.ackThrough(waited) })
	}
}

// ack lets the browser send another picture, but not sooner than the pace allows.
func (v *view) ack() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ackOldest()
}

func (v *view) ackThrough(seq uint32) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for len(v.waiting) > 0 && v.waiting[0].seq <= seq {
		v.ackOldest()
	}
}

// ackOldest acknowledges the oldest picture. The caller holds mu.
func (v *view) ackOldest() {
	if len(v.waiting) == 0 || v.browser == nil {
		return
	}
	id := v.waiting[0].id
	v.waiting = v.waiting[1:]
	now := time.Now()
	at := now
	if v.nextAck.After(now) {
		at = v.nextAck
	}
	v.nextAck = at.Add(pictureGap)
	c, session := v.browser, v.session
	time.AfterFunc(at.Sub(now), func() { c.post(session, "Page.screencastFrameAck", map[string]any{"sessionId": id}) })
}

// typing puts input of the user in line. Moves and turns of the wheel that wait become one.
func (v *view) typing(m panelMessage) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.browser == nil {
		return
	}
	if m.Type == "mouse" && (m.Event == "move" || m.Event == "wheel") {
		n := len(v.inputs)
		if n > 0 && v.inputs[n-1].Type == "mouse" && v.inputs[n-1].Event == m.Event && v.inputs[n-1].Modifiers == m.Modifiers {
			m.DX += v.inputs[n-1].DX
			m.DY += v.inputs[n-1].DY
			v.inputs[n-1] = m
			return
		}
		if n >= maxInputs/2 {
			return
		}
	}
	if len(v.inputs) >= maxInputs {
		return
	}
	v.inputs = append(v.inputs, m)
	select {
	case v.typed <- struct{}{}:
	default:
	}
}

// input sends what the user does to the browser, in order.
func (v *view) input() {
	for {
		select {
		case <-v.done:
			return
		case <-v.typed:
		}
		for {
			v.mu.Lock()
			if len(v.inputs) == 0 {
				v.mu.Unlock()
				break
			}
			m := v.inputs[0]
			v.inputs = v.inputs[1:]
			// Nothing is typed into a page that the user cannot see.
			c, session, target, casting := v.browser, v.session, v.target, v.casting
			scaleX, scaleY := 1.0, 1.0
			if v.imageWidth > 0 && v.imageHeight > 0 && v.pageWidth > 0 && v.pageHeight > 0 {
				scaleX, scaleY = v.pageWidth/v.imageWidth, v.pageHeight/v.imageHeight
			}
			v.mu.Unlock()
			if c == nil || session == "" || !casting {
				continue
			}
			switch m.Type {
			case "mouse":
				if params := mouseInput(m, scaleX, scaleY); params != nil {
					_, _ = c.call(session, "Input.dispatchMouseEvent", params, inputTimeout)
				}
			case "key":
				if params := keyInput(m); params != nil {
					_, _ = c.call(session, "Input.dispatchKeyEvent", params, inputTimeout)
				}
			case "paste":
				if len(m.Text) > maxPasted {
					v.notice("The text is too long to paste here.")
				} else if m.Text != "" && utf8.ValidString(m.Text) {
					_, _ = c.call(session, "Input.insertText", map[string]any{"text": m.Text}, inputTimeout)
				}
			case "copy":
				if text := selection(c, session, target); text != "" {
					v.send(panelNews{Type: "copied", Text: text})
				}
			}
		}
	}
}

// mouseInput returns the parameters of Input.dispatchMouseEvent, nil for what is not one. Only what is
// listed here reaches the browser.
func mouseInput(m panelMessage, scaleX, scaleY float64) map[string]any {
	kind, ok := map[string]string{"down": "mousePressed", "up": "mouseReleased", "move": "mouseMoved", "wheel": "mouseWheel"}[m.Event]
	if !ok {
		return nil
	}
	within := func(value, scale float64, limit int) float64 { return min(max(value*scale, 0), float64(limit)) }
	params := map[string]any{
		"type": kind, "x": within(m.X, scaleX, 2*maxPanelWidth), "y": within(m.Y, scaleY, 2*maxPanelWidth),
		"modifiers": m.Modifiers & 15, "buttons": m.Buttons & 31, "button": "none",
	}
	if slices.Contains([]string{"left", "middle", "right", "back", "forward"}, m.Button) {
		params["button"] = m.Button
	}
	switch m.Event {
	case "down", "up":
		params["clickCount"] = min(max(m.Clicks, 1), 3)
	case "wheel":
		params["deltaX"], params["deltaY"] = min(max(m.DX, -10000), 10000), min(max(m.DY, -10000), 10000)
	}
	return params
}

// keyInput returns the parameters of Input.dispatchKeyEvent, nil for what is not let through. The keys
// that paste are not: the clipboard is only read by the page of the app, when the user pastes there.
func keyInput(m panelMessage) map[string]any {
	const alt, control, meta, shift = 1, 2, 4, 8
	if m.Key == "" || len(m.Key) > 32 || len(m.Code) > 32 || m.Event != "down" && m.Event != "up" {
		return nil
	}
	modifiers := m.Modifiers & 15
	command := modifiers&(control|meta) != 0
	lower := strings.ToLower(m.Key)
	if command && (lower == "v" || m.Code == "KeyV") || modifiers&shift != 0 && m.Key == "Insert" || m.Key == "Paste" {
		return nil
	}
	params := map[string]any{
		"type": "keyUp", "key": m.Key, "code": m.Code, "modifiers": modifiers, "autoRepeat": m.Repeat,
		"windowsVirtualKeyCode": min(max(m.KeyCode, 0), 255), "location": min(max(m.Location, 0), 3),
	}
	if m.Event == "up" {
		return params
	}
	params["type"] = "rawKeyDown"
	// Control and Alt together are AltGr on Windows, which types. Alt alone only does with a letter
	// that no key has by itself.
	r, size := utf8.DecodeRuneInString(m.Key)
	text := ""
	switch {
	case m.Key == "Enter" && !command:
		text = "\r"
	case size != len(m.Key) || r < ' ' || r == 0x7f || modifiers&meta != 0:
	case (modifiers&control != 0) == (modifiers&alt != 0) || modifiers&control == 0 && r > 0x7f:
		text = m.Key
	}
	if text != "" {
		params["type"], params["text"], params["unmodifiedText"] = "keyDown", text, text
	}
	// Without a window, the browser does not have this shortcut.
	if command && modifiers&alt == 0 && lower == "a" {
		params["commands"] = []string{"selectAll"}
	}
	return params
}

// selectionScript reads the selected text, in a world of its own that the page cannot change.
const selectionScript = `(() => {
	const e = document.activeElement;
	if (e && (e.tagName === "TEXTAREA" || e.tagName === "INPUT") && typeof e.selectionStart === "number")
		return e.type === "password" ? "" : e.value.substring(e.selectionStart, e.selectionEnd);
	return String(getSelection());
})()`

// selection returns the text that is selected in the tab, for the user to copy.
func selection(c *controlled, session, target string) string {
	result, err := c.call(session, "Page.createIsolatedWorld", map[string]any{"frameId": target}, callTimeout)
	var world struct {
		ExecutionContextID int `json:"executionContextId"`
	}
	if err != nil || json.Unmarshal(result, &world) != nil || world.ExecutionContextID == 0 {
		return ""
	}
	result, err = c.call(session, "Runtime.evaluate",
		map[string]any{"expression": selectionScript, "contextId": world.ExecutionContextID, "returnByValue": true}, callTimeout)
	var answer struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err != nil || json.Unmarshal(result, &answer) != nil {
		return ""
	}
	return clip(answer.Result.Value, maxPasted)
}
