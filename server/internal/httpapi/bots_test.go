package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/testkit"
)

func text(s string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"text": s})
	return b
}

// pc is a computer that follows the bots of its person, as an app does.
type pc struct {
	*testkit.App
	tag   string
	last  int64
	bots  map[string]string
	chats map[string]api.BotChat
	items map[string]string
	got   map[string]int64 // for each chat
}

func computer(a *testkit.App) *pc {
	return &pc{App: a, bots: map[string]string{}, chats: map[string]api.BotChat{}, items: map[string]string{}, got: map[string]int64{}}
}

func (x *pc) follow(t *testing.T, more string) (pages int) {
	t.Helper()
	for {
		c := do[api.BotChanges](t, x.App, "GET", api.PathBots+fmt.Sprint("?after=", x.last), nil)
		if c.Last < x.last {
			t.Error("it went back")
		}
		x.tag, x.last = c.Tag, c.Last
		for _, b := range c.Bots {
			if delete(x.bots, b.ID); !b.Deleted {
				x.bots[b.ID] = string(b.Body)
			} else if b.Body != nil {
				t.Error("a deleted bot still says something")
			}
		}
		for _, b := range c.Chats {
			if delete(x.chats, b.ID); !b.Deleted {
				x.chats[b.ID] = b
			} else if b.Body != nil || b.Bot != "" {
				t.Error("a deleted chat still says something")
			}
		}
		for _, b := range c.Chats {
			for next := !b.Deleted; next; pages++ {
				i := do[api.BotItems](t, x.App, "GET", path(api.PathBotItems, b.ID)+fmt.Sprint("?after=", x.got[b.ID], more), nil)
				for _, one := range i.Items {
					x.items[fmt.Sprint(b.ID, " ", one.ID)] = string(one.Body)
				}
				x.got[b.ID], next = i.Last, i.More
			}
		}
		if !c.More {
			return pages
		}
	}
}

func (x *pc) push(t *testing.T, bot, chat string, busy bool, items ...api.BotItem) error {
	t.Helper()
	return x.Do(t.Context(), "POST", path(api.PathBotChat, chat), api.PushBotChat{Bot: bot, Body: text("chat"), Busy: busy, Items: items}, nil)
}

func owner(t *testing.T, s *testkit.Server) *pgx.Conn {
	t.Helper()
	db, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	return db
}

func TestBots(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	db := owner(t, s)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	office, home, other := computer(rani), computer(s.SignIn(t, "rani")), computer(ali)

	bot, chat := rand.Text(), rand.Text()
	want(t, "a chat without a bot", office.push(t, bot, chat, false), api.CodeNotFound)
	do[any](t, rani, "PUT", path(api.PathBot, bot), api.SaveBot{Body: text("reviewer")})
	want(t, "push", office.push(t, bot, chat, true, api.BotItem{ID: 1, Body: text("Hi")}, api.BotItem{ID: 2, Body: text("Hel")}), "")
	want(t, "push again", office.push(t, bot, chat, false, api.BotItem{ID: 2, Body: text("Hello \x00 <b>")}), "")
	home.follow(t, "")
	if len(home.bots) != 1 || len(home.items) != 2 || home.items[chat+" 2"] != string(text("Hello \x00 <b>")) || home.chats[chat].Mine || home.chats[chat].Busy || home.chats[chat].Computer == "" {
		t.Error(home)
	}
	// Who has sent something has it already, unless it says that it does not.
	if office.follow(t, ""); len(office.items) != 0 || !office.chats[chat].Mine {
		t.Error(office)
	}
	if again := computer(rani); again.follow(t, "&all=1") != 1 || len(again.items) != 2 {
		t.Error(again)
	}

	// Nobody else sees any of it, not even the same IDs, and not an Owner of the same organization either.
	for who, x := range map[string]*pc{"ali": other} {
		if x.follow(t, "&all=1"); len(x.bots)+len(x.chats)+len(x.items) != 0 {
			t.Error(who, "sees", x)
		}
		want(t, who+" reads", x.Do(ctx, "GET", path(api.PathBotItems, chat), nil, nil), api.CodeNotFound)
		want(t, who+" takes", x.Do(ctx, "POST", path(api.PathBotTake, chat), api.TakeBotChat{Anyway: true}, nil), api.CodeNotFound)
		want(t, who+" adds to the bot", x.push(t, bot, chat, false, api.BotItem{ID: 1, Body: text("Mine")}), api.CodeNotFound)
		want(t, who+" deletes the chat", x.Do(ctx, "DELETE", path(api.PathBotChat, chat), nil, nil), api.CodeNotFound)
		want(t, who+" deletes the bot", x.Do(ctx, "DELETE", path(api.PathBot, bot), nil, nil), api.CodeNotFound)
		do[any](t, x.App, "PUT", path(api.PathBot, bot), api.SaveBot{Body: text("theirs")})
	}
	if home.follow(t, ""); home.bots[bot] != string(text("reviewer")) {
		t.Error("ali has changed the bot of rani")
	}

	// Another computer takes the chat.
	want(t, "add to a chat of another computer", home.push(t, bot, chat, false, api.BotItem{ID: 3, Body: text("x")}), api.CodeMoved)
	want(t, "work", office.push(t, bot, chat, true), "")
	want(t, "take while it works", home.Do(ctx, "POST", path(api.PathBotTake, chat), api.TakeBotChat{Anyway: true}, nil), api.CodeBusy)
	if _, err := db.Exec(ctx, "UPDATE bot_chats SET heard = now() - interval '3 minutes'"); err != nil {
		t.Fatal(err)
	}
	want(t, "take from one that is silent", home.Do(ctx, "POST", path(api.PathBotTake, chat), api.TakeBotChat{}, nil), api.CodeSilent)
	want(t, "it says something again", office.push(t, bot, chat, true), "")
	want(t, "take while it works again", home.Do(ctx, "POST", path(api.PathBotTake, chat), api.TakeBotChat{Anyway: true}, nil), api.CodeBusy)
	want(t, "done", office.push(t, bot, chat, false), "")
	taken := do[api.BotMark](t, home.App, "POST", path(api.PathBotTake, chat), api.TakeBotChat{})
	if again := do[api.BotMark](t, home.App, "POST", path(api.PathBotTake, chat), api.TakeBotChat{}); again != taken {
		t.Error("it was taken twice:", again, taken)
	}
	if home.follow(t, ""); home.last != taken.Change || !home.chats[chat].Mine {
		t.Error(taken, home)
	}
	want(t, "the old one goes on", office.push(t, bot, chat, false, api.BotItem{ID: 3, Body: text("x")}), api.CodeMoved)
	in := api.PushBotChat{Bot: bot, Body: text("chat"), Items: []api.BotItem{{ID: 3, Body: text("From home")}}}
	pushed := do[api.BotMark](t, home.App, "POST", path(api.PathBotChat, chat), in)
	in.Items = nil
	if beat := do[api.BotMark](t, home.App, "POST", path(api.PathBotChat, chat), in); beat != pushed {
		t.Error("nothing new, but it counts as a change:", beat, pushed)
	}
	if office.follow(t, ""); office.last != pushed.Change {
		t.Error(office.last, pushed)
	}
	if office.items[chat+" 3"] != string(text("From home")) || office.chats[chat].Mine {
		t.Error(office)
	}

	// Any of them can delete it, and it does not come back.
	do[any](t, rani, "DELETE", path(api.PathBot, bot), nil)
	if home.follow(t, ""); len(home.bots)+len(home.chats) != 0 {
		t.Error(home)
	}
	want(t, "save a deleted bot", rani.Do(ctx, "PUT", path(api.PathBot, bot), api.SaveBot{Body: text("x")}, nil), api.CodeNotFound)
	want(t, "add to a deleted chat", home.push(t, bot, chat, false), api.CodeNotFound)
	var size, rows int
	if err := db.QueryRow(ctx, "SELECT (SELECT size FROM bot_owners o JOIN persons p ON p.id = o.person WHERE p.name ILIKE 'rani'), (SELECT count(*) FROM bot_items)").Scan(&size, &rows); err != nil || size != 0 || rows != 0 {
		t.Error("what is left:", size, rows, err)
	}
}

func TestBotLimits(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	s.Orgs.SetBotSize(5 << 20)
	_, rani := s.Org(t, s.Operator(t), "A", "rani")
	x := computer(rani)
	bot, chat := rand.Text(), rand.Text()
	save := func(id string, body json.RawMessage) error {
		return rani.Do(ctx, "PUT", path(api.PathBot, id), map[string]any{"body": body}, nil)
	}
	want(t, "a path as an ID", save("..%2f..%2fetc", text("x")), api.CodeInvalid)
	want(t, "no object", save(bot, json.RawMessage(`[1]`)), api.CodeInvalid)
	want(t, "nothing", save(bot, json.RawMessage(`null`)), api.CodeInvalid)
	want(t, "a large bot", save(bot, text(strings.Repeat("x", api.MaxBotBody))), api.CodeInvalid)
	want(t, "save", save(bot, text("x")), "")
	want(t, "item 0", x.push(t, bot, chat, false, api.BotItem{ID: 0, Body: text("x")}), api.CodeInvalid)
	want(t, "an item twice", x.push(t, bot, chat, false, api.BotItem{ID: 1, Body: text("x")}, api.BotItem{ID: 1, Body: text("x")}), api.CodeInvalid)
	want(t, "a large item", x.push(t, bot, chat, false, api.BotItem{ID: 1, Body: text(strings.Repeat("x", api.MaxBotItemBody))}), api.CodeInvalid)
	// The same item counts once.
	big := text(strings.Repeat("x", 500<<10))
	for range 15 {
		want(t, "the same again", x.push(t, bot, chat, false, api.BotItem{ID: 1, Body: big}), "")
	}
	var last error
	n := 1
	for ; last == nil && n < 20; n++ {
		last = x.push(t, bot, chat, false, api.BotItem{ID: n + 1, Body: big})
	}
	want(t, "full", last, api.CodeFull)
	if n != 11 {
		t.Error("full after", n)
	}
	// What makes it smaller works, and so does the rest then.
	want(t, "a smaller one", x.push(t, bot, chat, false, api.BotItem{ID: 1, Body: text("x")}), "")
	want(t, "room again", x.push(t, bot, chat, false, api.BotItem{ID: 11, Body: big}), "")
	all := computer(rani)
	if pages := all.follow(t, "&all=1"); pages < 2 || len(all.items) != 11 {
		t.Error(pages, len(all.items))
	}
	res, err := http.DefaultClient.Do(rani.Request(ctx, "GET", path(api.PathBotItems, chat)+"?all=1", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if n, err := io.Copy(io.Discard, res.Body); err != nil || n > 4<<20 {
		t.Error("an answer has", n, err)
	}
}

// Whatever the computers do at once, nobody misses a change.
func TestBotsAtOnce(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	_, rani := s.Org(t, s.Operator(t), "A", "rani")
	home := computer(s.SignIn(t, "rani"))
	bot := rand.Text()
	do[any](t, rani, "PUT", path(api.PathBot, bot), api.SaveBot{Body: text("x")})
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			x, chat := computer(rani), rand.Text()
			for n := range 8 {
				if err := x.push(t, bot, chat, false, api.BotItem{ID: n + 1, Body: text("x")}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { all.Wait(); close(done) }()
	for going := true; going; {
		select {
		case <-done:
			going = false
		case <-time.After(20 * time.Millisecond):
		}
		home.follow(t, "")
	}
	if len(home.items) != 32 || len(home.chats) != 4 {
		t.Error(len(home.items), len(home.chats))
	}
}

func TestBotWatch(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	home := s.SignIn(t, "rani")
	none := ""
	seen := do[api.Versions](t, home, "POST", api.PathWatch, api.Versions{Bots: &none})
	theirs := do[api.Versions](t, ali, "POST", api.PathWatch, api.Versions{Bots: &none})
	old := do[api.Versions](t, rani, "POST", api.PathWatch, api.Versions{})
	if seen.Bots == nil || *seen.Bots == "" || old.Bots != nil {
		t.Fatal(seen, old)
	}
	next, quiet := make(chan api.Versions, 1), make(chan string, 2)
	go func() {
		var out api.Versions
		if home.Do(t.Context(), "POST", api.PathWatch, seen, &out) == nil {
			next <- out
		}
	}()
	for who, x := range map[string]struct {
		a *testkit.App
		v api.Versions
	}{"ali": {ali, theirs}, "an older app": {rani, old}} {
		go func() {
			if x.a.Do(t.Context(), "POST", api.PathWatch, x.v, nil) == nil {
				quiet <- who
			}
		}()
	}
	time.Sleep(200 * time.Millisecond)
	do[any](t, rani, "PUT", path(api.PathBot, rand.Text()), api.SaveBot{Body: text("x")})
	select {
	case v := <-next:
		if *v.Bots == *seen.Bots {
			t.Error(*v.Bots)
		}
	case <-time.After(5 * time.Second):
		t.Error("nobody has told")
	}
	select {
	case who := <-quiet:
		t.Error(who, "was woken")
	case <-time.After(300 * time.Millisecond):
	}
}

// Somebody who is in no organization anymore.
func TestBotsAlone(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	db := owner(t, s)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	id, ali := s.Join(t, rani, org, "ali", api.Member)
	do[any](t, ali, "PUT", path(api.PathBot, rand.Text()), api.SaveBot{Body: text("x")})
	do[any](t, rani, "DELETE", path(api.PathMember, org, id), nil)
	want(t, "read", ali.Do(ctx, "GET", api.PathBots, nil, nil), api.CodeForbidden)
	want(t, "write", ali.Do(ctx, "PUT", path(api.PathBot, rand.Text()), api.SaveBot{Body: text("x")}, nil), api.CodeForbidden)
	count := func(q string) (n int) {
		t.Helper()
		if _, err := db.Exec(ctx, "SELECT forget_bots()"); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("SELECT count(*) FROM bot_owners WHERE alone IS NOT NULL") != 1 || count("SELECT count(*) FROM bots") != 1 {
		t.Error("gone at once, or not noticed")
	}
	if _, err := db.Exec(ctx, "UPDATE bot_owners SET alone = now() - interval '31 days'"); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT count(*) FROM bots"); n != 0 {
		t.Error(n, "are left")
	}
}

// An app deletes its copy only if the device was removed, and not if the token is only too old.
func TestRevoked(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	db := owner(t, s)
	_, rani := s.Org(t, s.Operator(t), "A", "rani")
	home := s.SignIn(t, "rani")
	revoked := func() bool {
		t.Helper()
		e, ok := home.Do(t.Context(), "GET", api.PathMe, nil, nil).(*api.Error)
		if !ok || e.Code != api.CodeSignedOut {
			t.Fatal(e)
		}
		return e.Revoked
	}
	if _, err := db.Exec(t.Context(), "UPDATE devices SET seen = now() - interval '1 year' WHERE id = $1", home.Device()); err != nil {
		t.Fatal(err)
	}
	if revoked() {
		t.Error("one that was away counts as removed")
	}
	do[any](t, rani, "DELETE", path(api.PathDevice, home.Device()), nil)
	if !revoked() {
		t.Error("one that was removed does not know it")
	}
}
