package ui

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

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/notify"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
	"foxterm/internal/usecase/notices"
)

const (
	// How long closing the app waits for the notification service, and Problem and SendTest for its
	// answer.
	stopWait  = time.Second
	checkWait = 2 * time.Second
	testWait  = 5 * time.Second
)

const (
	// The sound to ask for on Linux, of the freedesktop sound naming specification.
	linuxSound = "message-new-instant"
)

// otherSessions is notices.OtherSessions for the computers that this one is connected with.
func otherSessions(list []client.State, choices map[string]settings.OtherSessions) ([]session.Info, map[string]notify.Remote) {
	computers := make([]notices.Computer, len(list))
	for i, c := range list {
		computers[i] = notices.Computer{ID: c.ID, Name: c.Name, Fresh: c.Fresh, Projects: c.Projects}
	}
	return notices.OtherSessions(computers, choices)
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
	// Chat is the ID of the chat if it is about a bot, and then there is no terminal.
	Chat string `json:"chat"`
}

func targetOf(i session.Info) target {
	if i.Bot {
		return target{terminal: i.ID, Chat: i.ID}
	}
	return target{terminal: i.ID, ProjectID: i.ProjectID, Name: i.Name}
}

// notifier is the notify.Sender of the app. Its methods return at once: one goroutine uses the desktop,
// so that a notification service that does not answer holds up nothing else.
type notifier struct {
	desktop desktop
	// choices returns what the user wants a notification to have.
	choices func() settings.Notifications
	// lang returns the language to write them in. It can be nil, for English.
	lang func() locale.Lang
	// organization returns the name of the one that a project belongs to, or "". It can be nil.
	organization func(projectID string) string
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
		x.Session.Project, x.Session.Name = notices.Shorten(x.Session.Project, notices.NameLength), notices.Shorten(x.Session.Name, notices.NameLength)
	}
	choices := n.choices()
	m := &message{id: x.ID, title: notices.Plain(x.Title(langOf(n.lang))), body: notices.Plain(x.Body(langOf(n.lang))), sound: choices.Sound}
	if x.Count == 1 && n.organization != nil {
		// The window may show another one now.
		if name := n.organization(x.Session.ProjectID); name != "" {
			m.body = strings.TrimPrefix(m.body+" · "+notices.Plain(notices.Shorten(name, notices.NameLength)), " · ")
		}
	}
	if choices.Details {
		if d := notices.Detail(x); d != "" {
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
		if i < 0 && t.Chat == "" {
			i = slices.IndexFunc(sessions, func(s session.Info) bool { return !s.Bot && s.ProjectID == t.ProjectID && s.Name == t.Name })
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
	n.put(n.testID, &message{id: n.testID, title: locale.T(langOf(n.lang), "Test notification"), body: locale.T(langOf(n.lang), "FoxTerm can show notifications."), sound: sound})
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
