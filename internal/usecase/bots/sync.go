package bots

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/org"
	"foxterm/internal/domain/session"
	"foxterm/protocol/api"
)

// The bots and their chats are also on a server, if the user wants that, for their other computers. What is on this computer
// counts here: nobody waits for the server but Continue. This file sends, and receive.go gets what the others have sent.

const (
	// pushTime is how long the others wait for what a bot does while it works. The end of a turn is sent at once.
	pushTime = 5 * time.Second
	// waitTime is the first time between attempts, see retries.
	waitTime = time.Second
	// fullTime is how long nothing is sent after the server had no more room, unless something was deleted.
	fullTime = 5 * time.Minute
	// callTime is how long a request can take.
	callTime = time.Minute
	// batchSize is how many bytes of items a request has, with one more item at most.
	batchSize = 1 << 20
	longTime  = time.Hour
)

// retries are the times between attempts, in waitTimes. The last one repeats.
var retries = []time.Duration{1, 2, 5, 15, 30}

// syncing is what is kept about the server.
type syncing struct {
	// Account is the one whose server has the bots, if On. Asked means that the user has decided about it.
	Account string `json:"account,omitempty"`
	On      bool   `json:"on,omitempty"`
	Asked   bool   `json:"asked,omitempty"`
	// Tag and Last are the ones of api.BotChanges. Skipped means that there was something that this version does not know.
	Tag     string `json:"tag,omitempty"`
	Last    int64  `json:"last,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
	// Bots has for each bot what the server knows of it, see digest.
	Bots map[string]string `json:"bots,omitempty"`
	// GoneBots and GoneChats were deleted here, and the server does not know it yet.
	GoneBots  []string `json:"goneBots,omitempty"`
	GoneChats []string `json:"goneChats,omitempty"`
	// Folders has the ID of the project that the user has chosen for the name of one on another computer.
	Folders map[string]string `json:"folders,omitempty"`
}

// link is how this computer talks to the server now. But for ctx and woken, it belongs to Service.mu.
type link struct {
	ctx     context.Context
	stop    context.CancelFunc
	woken   chan struct{}
	started bool
	// pull means that the server has something new, or may have.
	pull bool
	// held has an account that the user is about to sign out of. Nothing is sent or received then.
	held    string
	problem bot.SyncProblem
	text    string
	attempt int
	// retry is when the next attempt may be, and full when the server has had no more room.
	retry, full time.Time
}

func newLink() link {
	ctx, stop := context.WithCancel(context.Background())
	return link{ctx: ctx, stop: stop, woken: make(chan struct{}, 1), pull: true}
}

// errAgain means that the server knows something that this computer does not. It is asked before the next attempt.
var errAgain error = again{}

// again is never shown to the user.
type again struct{}

func (again) Error() string { return "again" }

func code(err error) api.Code {
	if e, ok := errors.AsType[*api.Error](err); ok {
		return e.Code
	}
	return ""
}

func digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:16])
}

func encode(v any) json.RawMessage {
	body, err := json.Marshal(v)
	if err != nil {
		panic(err) // they are only text, numbers, and times
	}
	return body
}

func botBody(b bot.Bot) json.RawMessage {
	return encode(bot.SharedBot{Profile: b.Profile, Created: b.Created.UTC()})
}

func (s *Service) poke() {
	select {
	case s.link.woken <- struct{}{}:
	default:
	}
}

// onLocked reports whether anything is sent or received.
func (s *Service) onLocked() bool {
	return s.cfg.Call != nil && s.sync.On && s.sync.Account != "" && s.link.held != s.sync.Account
}

// syncLocked describes it for the window.
func (s *Service) syncLocked() bot.Sync {
	out := bot.Sync{Account: s.sync.Account, On: s.sync.On, Asked: s.sync.Asked}
	if s.sync.On {
		out.Problem, out.Text = s.link.problem, s.link.text
		if out.Problem == "" && !s.link.full.IsZero() {
			out.Problem = bot.SyncFull
		}
	}
	for _, c := range s.chats {
		if s.unsentLocked(c) {
			out.Unsent++
		}
	}
	return out
}

// unsentLocked reports whether the server does not have all of a chat of this computer.
func (s *Service) unsentLocked(c *chat) bool {
	return !c.Sharing.Elsewhere && (!c.Sharing.Shared || c.Sharing.Unsent)
}

// Choose says which server has the bots from now on, or with "" that none has. What a server has stays there.
func (s *Service) Choose(account string) error {
	if err := s.open(); err != nil {
		return err
	}
	s.exchanging.Lock()
	defer s.exchanging.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.sync
	s.sync.On, s.sync.Asked = account != "", true
	if account != "" {
		s.sync.Account = account
	}
	s.link.pull, s.link.problem, s.link.text, s.link.attempt, s.link.retry, s.link.full = true, "", "", 0, time.Time{}, time.Time{}
	if err := s.keepLocked(); err != nil {
		s.sync = before
		return err
	}
	s.startLocked()
	s.cfg.OnChange()
	return nil
}

// News is what orgs.Service hears from a server: api.Versions.Bots, which is nil from one that has no bots, or why it has not
// answered. It returns at once.
func (s *Service) News(account string, version *string, err error) {
	if s == nil || s.cfg.Call == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.onLocked() || account != s.sync.Account || s.closed {
		return
	}
	before := s.link.problem
	switch e, _ := errors.AsType[*api.Error](err); {
	case e != nil && e.Code == api.CodeSignedOut && e.Revoked:
		// The user has removed this computer, perhaps because somebody else has it.
		go func() {
			if err := s.Leave(account, true); err != nil {
				log.Printf("cannot delete the chats of a server that has removed this computer: %v", err)
			}
		}()
		return
	case e != nil && e.Code == api.CodeSignedOut:
		s.link.problem, s.link.text = bot.SyncSignedOut, ""
	case err != nil:
		s.link.problem, s.link.text = bot.SyncSilent, ""
	case version == nil:
		s.link.problem, s.link.text = bot.SyncOld, ""
	default:
		if s.link.problem != bot.SyncRefused {
			s.link.problem, s.link.text, s.link.attempt, s.link.retry = "", "", 0, time.Time{}
		}
		if *version != s.versionLocked() {
			s.link.pull = true
		}
		s.startLocked()
		s.poke()
	}
	if s.link.problem != before {
		s.cfg.OnChange()
	}
}

// versionLocked is what api.Versions.Bots would be if nothing was new.
func (s *Service) versionLocked() string { return api.BotVersion(s.sync.Tag, s.sync.Last) }

// Rename is called when the same person has signed in to the server again, which is another account then.
func (s *Service) Rename(from, to string) error {
	if s == nil {
		return nil
	}
	s.exchanging.Lock()
	defer s.exchanging.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sync.Account != from {
		return nil
	}
	// The server takes this computer for another one. It says so for each chat, see receivedLocked.
	s.sync.Account, s.sync.Last, s.link.pull = to, 0, true
	s.link.problem, s.link.text, s.link.attempt, s.link.retry = "", "", 0, time.Time{}
	s.cfg.OnChange()
	return s.keepLocked()
}

// Hold stops everything with a server while the user signs out of it, so that it does not count as removed by somebody.
func (s *Service) Hold(account string, on bool) {
	if s == nil {
		return
	}
	if on {
		s.exchanging.Lock() // what is under way ends first
		defer s.exchanging.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link.held = ""; on {
		s.link.held = account
	}
	s.poke()
}

// Leave forgets a server that the user is not signed in to anymore. With remove, it deletes the chats that the server has all
// of, and the bots without any other chat.
func (s *Service) Leave(account string, remove bool) error {
	if s == nil {
		return nil
	}
	s.exchanging.Lock()
	defer s.exchanging.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.link.held = ""
	if s.sync.Account != account {
		return nil
	}
	had := s.sync.Bots
	s.sync = syncing{Folders: s.sync.Folders, Tag: s.sync.Tag, Bots: had}
	s.link.problem, s.link.text, s.link.pull = "", "", true
	if !remove {
		s.cfg.OnChange()
		return s.keepLocked()
	}
	failed := s.forgetLocked(func(c *chat) bool {
		return c.status == bot.Idle && (c.Sharing.Elsewhere || c.Sharing.Shared && !c.Sharing.Unsent)
	})
	for _, b := range slices.Clone(s.bots) {
		used := false
		for _, c := range s.chats {
			used = used || c.BotID == b.ID
		}
		if !used && had[b.ID] == digest(botBody(b)) {
			failed = errors.Join(failed, s.dropBotLocked(b.ID))
		}
	}
	return failed
}

func (s *Service) goneLocked(id string) {
	if s.sync.Bots[id] != "" {
		s.sync.GoneBots = append(s.sync.GoneBots, id)
		delete(s.sync.Bots, id)
	}
}

// unsendLocked notes that the server does not have an item like this.
func (s *Service) unsendLocked(c *chat, item int) {
	i := c.find(item)
	if i == nil || c.Sharing.Elsewhere || s.cfg.Call == nil {
		return
	}
	i.Unsent, c.Sharing.Unsent = true, true
	delete(c.sending, item)
	if c.changedAt.IsZero() {
		c.changedAt = time.Now()
		s.poke()
	}
}

func (s *Service) startLocked() {
	if s.link.started || s.closed || !s.onLocked() {
		return
	}
	s.link.started = true
	go func() {
		for {
			wait, done := s.exchange(s.link.ctx, false)
			if done {
				return
			}
			select {
			case <-s.link.woken:
			case <-time.After(wait):
			case <-s.link.ctx.Done():
				return
			}
		}
	}()
}

// hangUp tells the server what there is to tell before FoxTerm ends, such as that no bot works anymore.
func (s *Service) hangUp() {
	s.mu.Lock()
	ready := s.onLocked() && s.link.problem == "" && s.link.started
	s.mu.Unlock()
	if ready {
		s.exchange(s.link.ctx, true)
	}
}

// exchange sends and receives what is due, and returns how long there is nothing else to do. last is for the time when FoxTerm
// ends.
func (s *Service) exchange(ctx context.Context, last bool) (wait time.Duration, done bool) {
	s.exchanging.Lock()
	defer s.exchanging.Unlock()
	s.mu.Lock()
	now := time.Now()
	switch {
	case s.closed && !last || ctx.Err() != nil:
		s.mu.Unlock()
		return 0, true
	case !s.onLocked() || s.link.problem == bot.SyncOld || s.link.problem == bot.SyncSignedOut:
		s.mu.Unlock()
		return longTime, false
	case now.Before(s.link.retry) && !last:
		wait = s.link.retry.Sub(now)
		s.mu.Unlock()
		return wait, false
	}
	account := s.sync.Account
	s.mu.Unlock()
	err := s.swap(ctx, account)
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.link.problem
	if before == bot.SyncOld || before == bot.SyncSignedOut {
		return longTime, false // News has said so meanwhile, and knows better
	}
	if err == nil {
		s.link.attempt, s.link.problem, s.link.text = 0, "", ""
		wait = s.dueLocked()
	} else {
		wait = s.cfg.Wait * retries[min(s.link.attempt, len(retries)-1)]
		s.link.attempt, s.link.retry = s.link.attempt+1, time.Now().Add(wait)
		if err != errAgain {
			s.link.problem, s.link.text = problem(err)
		}
	}
	if before != s.link.problem {
		s.cfg.OnChange()
	}
	return wait, false
}

func problem(err error) (bot.SyncProblem, string) {
	switch code(err) {
	case "", api.CodeLimit, api.CodeInternal:
		return bot.SyncSilent, err.Error()
	case api.CodeSignedOut:
		return bot.SyncSignedOut, ""
	case api.CodeNotFound:
		return bot.SyncOld, "" // everything that a server with bots does not find is taken care of before
	}
	return bot.SyncRefused, err.Error()
}

func (s *Service) call(ctx context.Context, account, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTime)
	defer cancel()
	return s.cfg.Call(ctx, account, method, path, in, out)
}

// swap is one round with the server.
func (s *Service) swap(ctx context.Context, account string) error {
	s.mu.Lock()
	pull := s.link.pull
	s.link.pull = false
	s.mu.Unlock()
	if pull {
		if err := s.pull(ctx, account); err != nil {
			s.mu.Lock()
			s.link.pull = true
			s.mu.Unlock()
			return err
		}
	}
	if err := s.sendGone(ctx, account); err != nil {
		return err
	}
	if err := s.sendBots(ctx, account); err != nil {
		return err
	}
	if err := s.sendChats(ctx, account); err != nil {
		return err
	}
	return s.pullItems(ctx, account)
}

// againLocked makes the next round begin with everything that the server has.
func (s *Service) againLocked() error {
	s.sync.Last, s.link.pull = 0, true
	return errAgain
}

func (s *Service) sendGone(ctx context.Context, account string) error {
	s.mu.Lock()
	bots, chats := slices.Clone(s.sync.GoneBots), slices.Clone(s.sync.GoneChats)
	s.mu.Unlock()
	send := func(pattern, id string, list *[]string) error {
		if err := s.call(ctx, account, "DELETE", org.Path(pattern, id), nil, nil); err != nil && code(err) != api.CodeNotFound {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		*list = slices.DeleteFunc(slices.Clone(*list), func(one string) bool { return one == id })
		s.link.full = time.Time{}
		return s.writeLocked()
	}
	for _, id := range chats {
		if err := send(api.PathBotChat, id, &s.sync.GoneChats); err != nil {
			return err
		}
	}
	for _, id := range bots {
		if err := send(api.PathBot, id, &s.sync.GoneBots); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) sendBots(ctx context.Context, account string) error {
	s.mu.Lock()
	bots := slices.Clone(s.bots)
	full := s.fullLocked()
	known := map[string]string{}
	for id, d := range s.sync.Bots {
		known[id] = d
	}
	s.mu.Unlock()
	for _, b := range bots {
		body := botBody(b)
		if full || known[b.ID] == digest(body) {
			continue
		}
		err := s.call(ctx, account, "PUT", org.Path(api.PathBot, b.ID), api.SaveBot{Body: body}, nil)
		s.mu.Lock()
		switch {
		case err == nil:
			if s.sync.Bots == nil {
				s.sync.Bots = map[string]string{}
			}
			s.sync.Bots[b.ID] = digest(body)
			deleted := s.botLocked(b.ID) == nil // meanwhile
			if deleted {
				s.goneLocked(b.ID)
			}
			if err = s.writeLocked(); err == nil && deleted {
				err = errAgain
			}
		case code(err) == api.CodeNotFound:
			err = s.againLocked()
		case code(err) == api.CodeFull:
			s.link.full, full, err = time.Now(), true, nil
		}
		s.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) fullLocked() bool {
	return !s.link.full.IsZero() && time.Since(s.link.full) < fullTime
}

func chatBody(c *chat) json.RawMessage { return encode(c.Share()) }

// dueAtLocked returns when the server has to hear of a chat, or false for never as it is now.
func (s *Service) dueAtLocked(c *chat) (time.Time, bool) {
	if c.Sharing.Elsewhere || c.local == bot.LocalServer || c.local == bot.LocalRefused || s.sync.Bots[c.BotID] == "" {
		return time.Time{}, false
	}
	busy := c.status != bot.Idle
	switch {
	case c.Sharing.Retake && !c.toldAt.IsZero():
		return c.toldAt.Add(s.cfg.Beat), true // see sendChat
	case !c.Sharing.Shared, c.Sharing.Retake, busy != c.Sharing.SentBusy:
		return time.Time{}, true
	case c.Sharing.Unsent || digest(chatBody(c)) != c.Sharing.Sent:
		if busy {
			return c.changedAt.Add(s.cfg.Push), true
		}
		return time.Time{}, true
	case busy:
		return c.toldAt.Add(s.cfg.Beat), true
	}
	return time.Time{}, false
}

// dueLocked returns how long the server needs to hear nothing.
func (s *Service) dueLocked() time.Duration {
	wait := longTime
	if s.link.pull {
		return 0
	}
	if s.fullLocked() {
		return time.Until(s.link.full.Add(fullTime))
	}
	for _, c := range s.chats {
		if at, ok := s.dueAtLocked(c); ok {
			wait = min(wait, max(0, time.Until(at)))
		}
	}
	return wait
}

func (s *Service) sendChats(ctx context.Context, account string) error {
	// Which server the projects belong to, without the lock.
	homes := map[string]string{}
	for _, p := range s.cfg.Projects() {
		homes[p.ID] = s.cfg.Home(p.ID)
	}
	s.mu.Lock()
	if s.fullLocked() {
		s.mu.Unlock()
		return nil
	}
	s.link.full = time.Time{}
	var due []*chat
	changed := false
	for _, c := range s.chats {
		local := c.local
		if home := homes[c.ProjectID]; home != "" && home != account {
			local = bot.LocalServer
		} else if local != bot.LocalRefused {
			local = ""
		}
		changed = changed || c.local != local
		c.local = local
		if at, ok := s.dueAtLocked(c); ok && !time.Now().Before(at) {
			due = append(due, c)
		}
	}
	s.mu.Unlock()
	// The last ones first: they are what the user wants on the other computer.
	slices.SortFunc(due, func(a, b *chat) int { return b.Created.Compare(a.Created) })
	var failed error
	for _, c := range due {
		err := s.sendChat(ctx, account, c)
		s.mu.Lock()
		switch code(err) {
		case api.CodeFull:
			s.link.full, err = time.Now(), nil
			for _, one := range s.chats {
				if _, ok := s.dueAtLocked(one); ok {
					one.local = bot.LocalFull
				}
			}
		case api.CodeInvalid:
			log.Printf("the server does not take a chat: %v", err)
			c.local, err = bot.LocalRefused, nil
		case api.CodeMoved, api.CodeNotFound:
			err = s.againLocked()
		}
		full := s.fullLocked()
		s.mu.Unlock()
		changed = true
		if failed = err; err != nil || full {
			break
		}
	}
	if changed {
		s.cfg.OnChange()
	}
	return failed
}

// sendChat sends what the server does not have of a chat.
func (s *Service) sendChat(ctx context.Context, account string, c *chat) error {
	s.mu.Lock()
	if s.chats[c.ID] != c || c.Sharing.Elsewhere {
		s.mu.Unlock()
		return nil
	}
	retake := c.Sharing.Retake
	if err := s.loadLocked(c); err != nil {
		c.local = bot.LocalRefused // it cannot be shown either
		s.mu.Unlock()
		log.Print(err)
		return nil
	}
	// The first time, the server needs all of it.
	var todo []int
	all := !c.Sharing.Shared
	for _, i := range c.items {
		if all || i.Unsent {
			todo = append(todo, i.ID)
		}
	}
	c.changedAt, c.sending = time.Time{}, map[int]bool{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if c.sending = nil; s.shown != c {
			c.restLocked()
		}
	}()
	if retake {
		var mark api.BotMark
		err := s.call(ctx, account, "POST", org.Path(api.PathBotTake, c.ID), api.TakeBotChat{Anyway: true}, &mark)
		if err != nil && code(err) != api.CodeBusy {
			return err
		}
		s.mu.Lock()
		if c.toldAt = time.Now(); err != nil {
			// The server says so for a while after FoxTerm has ended in the middle of a turn. Ask again later.
			s.mu.Unlock()
			return nil
		}
		c.Sharing.Retake, c.Sharing.Change = false, mark.Change
		s.mu.Unlock()
	}
	for first := true; first || len(todo) > 0; first = false {
		in := api.PushBotChat{Bot: c.BotID}
		s.mu.Lock()
		size := 0
		for len(todo) > 0 && len(in.Items) < api.MaxBotBatch && size < batchSize {
			i := c.find(todo[0])
			todo = todo[1:]
			if i == nil {
				continue
			} else if i.ID > api.MaxBotItem {
				i.Unsent = false // it never fits
				continue
			}
			body, err := i.Body()
			if err != nil {
				s.mu.Unlock()
				return err
			}
			size += len(body)
			in.Items = append(in.Items, api.BotItem{ID: i.ID, Body: body})
			c.sending[i.ID] = true
		}
		in.Body, in.Busy = chatBody(c), c.status != bot.Idle
		s.mu.Unlock()
		var mark api.BotMark
		if err := s.call(ctx, account, "POST", org.Path(api.PathBotChat, c.ID), in, &mark); err != nil {
			return err
		}
		s.mu.Lock()
		if s.chats[c.ID] != c { // it was deleted meanwhile
			s.sync.GoneChats = append(s.sync.GoneChats, c.ID)
			defer s.mu.Unlock()
			if err := s.writeLocked(); err != nil {
				return err
			}
			return errAgain
		}
		c.toldAt = time.Now()
		c.Sharing.Once, c.Sharing.Change, c.Sharing.Has, c.Sharing.Sent, c.Sharing.SentBusy = true, mark.Change, mark.Change, digest(in.Body), in.Busy
		c.Sharing.Shared = c.Sharing.Shared || len(todo) == 0
		for _, i := range in.Items {
			if c.sending[i.ID] {
				c.find(i.ID).Unsent = false
			}
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chats[c.ID] != c {
		return nil
	}
	c.Sharing.Unsent = slices.ContainsFunc(c.items, func(i bot.Item) bool { return i.Unsent })
	s.saveLocked(c)
	return s.writeLocked()
}

// suggestLocked returns the ID of the project here that a chat of another computer may be about.
func (s *Service) suggestLocked(c *chat, projects []session.Project) string {
	for _, id := range []string{c.ProjectID, s.sync.Folders[c.Project]} {
		if _, ok := find(projects, id); ok && id != "" {
			return id
		}
	}
	if i := slices.IndexFunc(projects, func(p session.Project) bool { return p.Name == c.Project }); i >= 0 {
		return projects[i].ID
	}
	return ""
}
