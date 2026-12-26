package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"foxterm/internal/notify"
	"foxterm/internal/remote/client"
	"foxterm/internal/session"
	"foxterm/internal/settings"
)

const (
	// How long closing the app waits for the notification service, and Problem and SendTest for its
	// answer.
	stopWait  = time.Second
	checkWait = 2 * time.Second
	testWait  = 5 * time.Second
)

const (
	// Longest detail of a notification, in characters.
	detailLength = 200
	// The sound to ask for on Linux, of the freedesktop sound naming specification.
	linuxSound = "message-new-instant"
	// Longest name of a project or terminal of another computer that is shown, in characters. An app
	// there has no longer ones, but what it sends is not to be trusted.
	nameLength = 32
)

// silenced returns the kinds of notification that the user has turned off.
func silenced(n settings.Notifications) map[notify.Kind]bool {
	return map[notify.Kind]bool{
		notify.NeedsPermission: !n.Enabled || !n.Permission,
		notify.AsksQuestion:    !n.Enabled || !n.Question,
		notify.WantsToSend:     !n.Enabled || !n.Send,
		notify.HasFinished:     !n.Enabled || !n.Finished,
		notify.HasFailed:       !n.Enabled || !n.Failed,
	}
}

// mutedProjects returns the IDs of the projects that the user has muted.
func mutedProjects(n settings.Notifications) map[string]bool {
	ids := map[string]bool{}
	for _, p := range n.Muted {
		ids[p.ID] = true
	}
	return ids
}

// otherSessions returns the terminals of the other computers, and what the rules have to know of each.
// choices says which of them the user wants to hear of.
func otherSessions(computers []client.State, choices map[string]settings.OtherSessions) ([]session.Info, map[string]notify.Remote) {
	var sessions []session.Info
	remote := map[string]notify.Remote{}
	for _, c := range computers {
		choice := choices[c.ID]
		for _, p := range c.Projects {
			for _, i := range p.Terminals {
				sessions = append(sessions, i)
				remote[i.ID] = notify.Remote{
					Computer: c.Name, Away: !c.Fresh,
					Off: choice == settings.NoSessions || choice == settings.AgentSessions && i.Origin == nil,
				}
			}
		}
	}
	return sessions, remote
}

// followProjects brings the muted projects of one computer, of this one if computer is empty, up to
// date with all projects that it has: each gets its latest name, and one that is gone is forgotten.
// It returns a new list, and reports whether that differs from muted.
func followProjects(muted []settings.MutedProject, computer string, projects []session.Project) ([]settings.MutedProject, bool) {
	var out []settings.MutedProject
	changed := false
	for _, m := range muted {
		of, id, ok := strings.Cut(m.ID, ":")
		if !ok {
			of, id = "", m.ID
		}
		if of == computer {
			i := slices.IndexFunc(projects, func(p session.Project) bool { return p.ID == id })
			if i < 0 {
				changed = true
				continue
			}
			changed = changed || m.Name != projects[i].Name
			m.Name = projects[i].Name
		}
		out = append(out, m)
	}
	return out, changed
}

// desktop shows notifications on this system. Only this file knows how, so that another way of sending
// can take the place of the one of Wails.
type desktop interface {
	// start and stop are called like the methods of a Wails service.
	start(context.Context, application.ServiceOptions) error
	stop() error
	// check says why notifications cannot be shown, although start succeeded.
	check(context.Context) error
	send(message) error
	// withdraw takes a notification away, if the system can.
	withdraw(id string) error
	// onClick sets what is called when the user clicks a notification, with its ID. It is called before
	// start, because a click that nothing listens for is lost.
	onClick(func(id string))
}

// message is all that the system gets of a notification.
type message struct {
	id, title, body string
	sound           bool
}

// wailsDesktop sends through the notification service of Wails. That one is not registered with the app:
// the page could call all of its methods, and if it failed to start, the app would not open.
type wailsDesktop struct {
	service *notifications.NotificationService
}

func (d wailsDesktop) start(ctx context.Context, options application.ServiceOptions) error {
	return d.service.ServiceStartup(ctx, options)
}

func (d wailsDesktop) stop() error { return d.service.ServiceShutdown() }

// check asks on Linux, where Wails starts without a session bus or a notification service, and only
// sending fails then.
func (wailsDesktop) check(ctx context.Context) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("no D-Bus session bus: %w", err)
	}
	defer conn.Close()
	server := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	if err := server.CallWithContext(ctx, "org.freedesktop.Notifications.GetServerInformation", 0).Err; err != nil {
		return fmt.Errorf("no notification service: %w", err)
	}
	return nil
}

func (d wailsDesktop) send(m message) error {
	sound := &notifications.NotificationSound{Silent: true}
	if m.sound {
		// Without a choice, Windows plays its own sound. A notification service on Linux only plays one that
		// is named, and only if it can.
		sound = nil
		if runtime.GOOS == "linux" {
			sound = &notifications.NotificationSound{Name: linuxSound}
		}
	}
	return d.service.SendNotification(notifications.NotificationOptions{
		ID: m.id, Title: m.title, Body: m.body, Sound: sound,
		// No Data: Wails hands all of it to the system.
	})
}

// withdraw does nothing on Windows: Wails cannot take a notification away there.
func (d wailsDesktop) withdraw(id string) error { return d.service.RemoveNotification(id) }

// onClick gives f an empty ID for a click that Wails cannot read, so that the window still opens.
func (d wailsDesktop) onClick(f func(id string)) {
	d.service.OnNotificationResponse(func(r notifications.NotificationResult) { f(r.Response.ID) })
}

// target is the terminal that a notification is about, as the page gets it after a click. A terminal has
// a new ID each time it is reopened, so the page finds it by project and name.
type target struct {
	// terminal is the latest ID of the terminal, to follow renames with.
	terminal  string
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
}

func targetOf(i session.Info) target {
	return target{terminal: i.ID, ProjectID: i.ProjectID, Name: i.Name}
}

// notifier is the notify.Sender of the app. Its methods return at once: one goroutine uses the desktop,
// so that a notification service that does not answer holds up nothing else.
type notifier struct {
	desktop desktop
	// choices returns what the user wants a notification to have.
	choices func() settings.Notifications
	// wake tells the goroutine that there is something to do, and done that it has ended.
	wake, done chan struct{}
	// clicked has the ID of a notification that was clicked, for the app to open.
	clicked chan string

	mu      sync.Mutex
	running bool
	// queued has what is left to do for each ID in order: send a message, or withdraw if it is nil.
	// Only the last thing counts, so this stays short while the service hangs.
	queued map[string]*message
	order  []string
	// results are told how sending what is queued for an ID went, if someone waits for that.
	results map[string]chan<- error
	// testID is the ID of the last test notification, or "".
	testID string
	// startErr is why the service could not start, and sendErr why the last notification was not shown.
	startErr, sendErr error
	// targets has the terminal of each notification about one session, by ID. It is only kept here,
	// because the system must not learn it, and also after the notification is gone: an old one can still
	// be clicked.
	targets map[string]target
}

func newNotifier(d desktop, choices func() settings.Notifications) *notifier {
	n := &notifier{
		desktop: d, choices: choices, wake: make(chan struct{}, 1), done: make(chan struct{}),
		clicked: make(chan string, 1),
		queued:  map[string]*message{}, results: map[string]chan<- error{}, targets: map[string]target{},
	}
	d.onClick(n.click)
	return n
}

func (n *notifier) start(ctx context.Context, options application.ServiceOptions) {
	err := n.desktop.start(ctx, options)
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		n.startErr = err
		log.Printf("cannot show notifications: %v", err)
		return
	}
	n.running = true
	go n.run()
}

// Send shows a notification, or replaces the one with the same ID.
func (n *notifier) Send(x notify.Notification) {
	n.remember(x) // with the whole names, which the click looks for
	if x.Computer != "" {
		x.Session.Project, x.Session.Name = shorten(x.Session.Project, nameLength), shorten(x.Session.Name, nameLength)
	}
	choices := n.choices()
	m := &message{id: x.ID, title: plain(x.Title()), body: plain(x.Body()), sound: choices.Sound}
	if choices.Details {
		if d := detail(x); d != "" {
			// Not a line of its own, because GNOME shows a new line as a space.
			m.body += ": " + d
		}
	}
	n.queue(x.ID, m)
}

// Withdraw takes a notification away, if the system can.
func (n *notifier) Withdraw(id string) { n.queue(id, nil) }

// remember keeps what a click on the notification opens. One about several sessions can take over the ID
// of one about a single session, and then only opens the window.
func (n *notifier) remember(x notify.Notification) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if x.Count > 1 {
		delete(n.targets, x.ID)
		return
	}
	n.targets[x.ID] = targetOf(x.Session)
}

// follow keeps up with the terminals that notifications are about: one can be renamed, and has a new ID
// once it is reopened. Call it after every change of the sessions.
func (n *notifier) follow(sessions []session.Info) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, t := range n.targets {
		i := slices.IndexFunc(sessions, func(s session.Info) bool { return s.ID == t.terminal })
		if i < 0 {
			i = slices.IndexFunc(sessions, func(s session.Info) bool { return s.ProjectID == t.ProjectID && s.Name == t.Name })
		}
		if i >= 0 {
			n.targets[id] = targetOf(sessions[i])
		}
	}
}

// click takes over a click on a notification. It can come on any thread, also before the window is
// ready, so it only leaves the ID for the app, and never waits.
func (n *notifier) click(id string) {
	select {
	case n.clicked <- id:
	default: // the window is about to open for an earlier click
	}
}

// open handles a click on the notification with the ID: it brings up the window, and tells the page
// which terminal to show, if that is one and it is known. It has no way to type into a terminal or to
// answer its question, and must not get one.
func (n *notifier) open(id string, sessions []session.Info, raise func(), show func(target)) {
	n.follow(sessions)
	n.mu.Lock()
	t, ok := n.targets[id]
	n.mu.Unlock()
	raise()
	if ok {
		show(t)
	}
}

// sendTest shows a notification that is about no session, past the rules, and reports how that went.
func (n *notifier) sendTest(ctx context.Context) error {
	result := make(chan error, 1)
	sound := n.choices().Sound
	n.mu.Lock()
	if !n.running {
		err := n.startErr
		n.mu.Unlock()
		return cmp.Or(err, errors.New("notifications have stopped"))
	}
	// A new ID, after taking the last one away: a notification that only replaces another one can
	// show without a banner.
	if n.testID != "" {
		n.put(n.testID, nil)
	}
	n.testID = rand.Text()
	n.results[n.testID] = result
	n.put(n.testID, &message{id: n.testID, title: "Test notification", body: "FoxTerm can show notifications.", sound: sound})
	n.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, testWait)
	defer cancel()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return fmt.Errorf("the notification service does not answer: %w", ctx.Err())
	}
}

// withdrawTest takes the test notification away, if the system can.
func (n *notifier) withdrawTest() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.testID != "" {
		n.put(n.testID, nil)
		n.testID = ""
	}
}

func (n *notifier) queue(id string, m *message) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.put(id, m)
}

// put queues while the caller holds mu, and drops what comes while the service is not running.
func (n *notifier) put(id string, m *message) {
	if !n.running {
		return
	}
	if _, ok := n.queued[id]; !ok {
		n.order = append(n.order, id)
	}
	n.queued[id] = m
	wake(n.wake)
}

func (n *notifier) run() {
	// On Windows, the toast library sets up COM on the thread of its first send.
	runtime.LockOSThread()
	defer close(n.done)
	for {
		n.mu.Lock()
		if len(n.order) == 0 {
			running := n.running
			n.mu.Unlock()
			if !running {
				break
			}
			<-n.wake
			continue
		}
		id := n.order[0]
		m := n.queued[id]
		n.order = n.order[1:]
		delete(n.queued, id)
		result := n.results[id]
		delete(n.results, id)
		n.mu.Unlock()

		if m == nil {
			if err := n.desktop.withdraw(id); err != nil {
				log.Printf("cannot withdraw a notification: %v", err)
			}
			continue
		}
		err := n.desktop.send(*m)
		if err != nil {
			log.Printf("cannot show a notification: %v", err)
		}
		n.mu.Lock()
		n.sendErr = err
		n.mu.Unlock()
		if result != nil {
			result <- err
		}
	}
	if err := n.desktop.stop(); err != nil {
		log.Printf("cannot stop notifications: %v", err)
	}
}

// close does what is queued and stops the service, but does not wait long for one that hangs.
func (n *notifier) close() {
	n.mu.Lock()
	running := n.running
	n.running = false
	n.mu.Unlock()
	if !running {
		return
	}
	wake(n.wake)
	select {
	case <-n.done:
	case <-time.After(stopWait):
		log.Print("the notification service does not answer")
	}
}

func (n *notifier) problem() error {
	n.mu.Lock()
	startErr, sendErr := n.startErr, n.sendErr
	n.mu.Unlock()
	if startErr != nil {
		return startErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkWait)
	defer cancel()
	if err := n.desktop.check(ctx); err != nil {
		return err
	}
	return sendErr
}

// NotificationService is all of the notifications that the UI can use: the page must not be able to say
// what one shows. It also starts and stops them with the app, which works without them.
type NotificationService struct {
	notifier *notifier
}

// ServiceStartup never fails, because the app would not open then.
func (s *NotificationService) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	s.notifier.start(ctx, options)
	return nil
}

func (s *NotificationService) ServiceShutdown() error {
	s.notifier.close()
	return nil
}

// SendTest shows a notification with a fixed text, also while the user looks at FoxTerm.
func (s *NotificationService) SendTest(ctx context.Context) error { return s.notifier.sendTest(ctx) }

// Problem says why notifications cannot be shown, or returns "" if nothing is known to be wrong.
func (s *NotificationService) Problem() string {
	if err := s.notifier.problem(); err != nil {
		return err.Error()
	}
	return ""
}

// detail is what a notification can tell besides the defaults: the command that needs permission, or
// the start of the answer. It is "" for other kinds, and for several sessions.
func detail(x notify.Notification) string {
	var text string
	switch x.Kind {
	case notify.NeedsPermission:
		// A question can be open too, and that is not a command.
		notQuestion := func(w string) bool { return !strings.HasPrefix(w, "AskUserQuestion") }
		if i := slices.IndexFunc(x.Session.Waiting, notQuestion); i >= 0 {
			text = x.Session.Waiting[i]
		}
	case notify.HasFinished:
		text = x.Session.LastMessage
	}
	return shorten(strings.TrimSpace(plain(text)), detailLength)
}

// shorten cuts text that is longer than n characters.
func shorten(text string, n int) string {
	if r := []rune(text); len(r) > n {
		// The cut can leave half of a joined emoji behind.
		return session.DropHidden(string(r[:n])) + "…"
	}
	return text
}

// markup has characters that look like the ones of markup, but mean nothing.
var markup = strings.NewReplacer("<", "‹", ">", "›", "&", "＆")

// plain makes text show as it is. Names are chosen by the user and can hold anything, and a notification
// service on Linux may read markup. Windows gets the text as XML, which Wails escapes.
func plain(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, session.DropHidden(text))
	if runtime.GOOS == "linux" {
		text = markup.Replace(text)
	}
	return text
}
