package shared

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func raw(changes ...string) (out []json.RawMessage) {
	for _, c := range changes {
		out = append(out, json.RawMessage(c))
	}
	return out
}

// start returns a draft with the text "ab😀\ncd" (7 units), of two owners.
func start(t testing.TB) (d *Draft, a, b string) {
	d = New()
	a, b = d.Join("one", ""), d.Join("two", "")
	if err := d.Push("one", a, 0, raw(`[[0,"ab😀","cd"]]`), nil); err != nil {
		t.Fatal(err)
	}
	return d, a, b
}

func TestRefused(t *testing.T) {
	d, a, b := start(t)
	text, version := d.Text(), d.Version()
	for name, change := range map[string]string{
		"not an array": `{"a":1}`, "null": `null`, "string": `"x"`, "number": `7`, "not JSON": `[7`, "two values": `[7] []`,
		"too short": `[6]`, "too long": `[8]`, "beyond the end": `[[8]]`, "overflow": `[2147483647,2147483647]`,
		"negative": `[-1,8]`, "fraction": `[6.5]`, "exponent": `[7e0]`, "zero keep": `[0,7]`, "zero delete": `[[0],7]`,
		"empty part": `[[],7]`, "no length": `[["x"],7]`, "number as line": `[[0,1],7]`, "nested": `[[0,["x"]],7]`,
		"line break in a line":       `[[0,"x\ny"],7]`,
		"return in a line":           `[[0,"x\r"],7]`,
		"half a pair, high":          `[[0,"\ud83d"],7]`,
		"half a pair, low":           `[[0,"\ude00"],7]`,
		"halves in two sections":     `[[0,"\ud83d"],[1,"\ude00"],6]`,
		"halves in two lines":        `[[0,"\ud83d","\ude00"],7]`,
		"not UTF-8":                  "[[0,\"\xff\"],7]",
		"delete half of an emoji":    `[3,[1],3]`,
		"insert inside an emoji":     `[3,[0,"x"],4]`,
		"sections meet in an emoji":  `[2,[1],[1,"x"],3]`,
		"delete and insert in pair":  `[3,[1,"x"],3]`,
		"second update of a push":    `[7]|[99]`,
		"wrong length for the first": `[3]`,
	} {
		err := d.Push("two", b, version, raw(strings.Split(change, "|")...), nil)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, err := range map[string]error{
		"a client of another owner":     d.Push("two", a, version, raw(`[7]`), nil),
		"a version that is not yet":     d.Push("two", b, version+1, raw(`[7]`), nil),
		"a cursor beyond the end":       d.Push("two", b, version, nil, &Cursor{0, 8}),
		"a cursor before the start":     d.Push("two", b, version, nil, &Cursor{-1, 0}),
		"too many updates":              d.Push("two", b, version, make([]json.RawMessage, MaxPush+1), nil),
		"too many bytes":                d.Push("two", b, version, raw(`[7,[0,"`+strings.Repeat("a", MaxPushBytes)+`"]]`), nil),
		"too many bytes in all of them": d.Push("two", b, version, slices.Repeat(raw(`[7`+strings.Repeat(" ", 2000)+`]`), MaxPush), nil),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What the editor can get right by opening the draft again.
	for name, err := range map[string]error{
		"a client that is not known":    d.Push("two", "x", version, raw(`[7]`), nil),
		"its own updates were not seen": d.Push("one", a, 0, raw(`[[0,"ab😀","cd"]]`), nil),
		"a version that is not kept":    d.Push("two", b, -1, raw(`[7]`), nil),
	} {
		if !errors.Is(err, ErrBehind) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := d.Push("two", b, version, raw(`[7,[0,"`+strings.Repeat("a", MaxRunes)+`"]]`), nil); !errors.Is(err, ErrLong) {
		t.Errorf("too long: %v", err)
	}
	if d.Text() != text || d.Version() != version || len(d.Cursors()) != 0 {
		t.Fatalf("the draft changed: %q at %d", d.Text(), d.Version())
	}
	// A pair in real emoji and in escapes is fine.
	if err := d.Push("two", b, version, raw(`[7,[0,"\ud83d\ude00\\ud800"]]`), nil); err != nil || d.Text() != text+`😀\ud800` {
		t.Fatalf("%v: %q", err, d.Text())
	}
}

// Sections of one kind that follow each other are kept as one, so that a change cannot be made to take
// much more memory than its JSON.
func TestSectionsAreMerged(t *testing.T) {
	c, err := parse([]byte(`[1,1,1,[1],[2],[0,"a"],[0,"b"],1]`), 7)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := c.MarshalJSON(); string(got) != `[3,[3],[0,"ab"],1]` {
		t.Fatalf("%s", got)
	}
}

// Many insertions at one place must not copy the text again and again.
func TestManyInsertionsAtOnePlace(t *testing.T) {
	d := New()
	a := d.Join("one", "")
	change := "[" + strings.Repeat(`[0,"a"],`, 20_000) + `[0,"b"]]`
	if err := d.Push("one", a, 0, raw(change), nil); err != nil || d.Text() != strings.Repeat("a", 20_000)+"b" {
		t.Fatal(err, len(d.Text()))
	}
}

func TestTake(t *testing.T) {
	d, a, b := start(t)
	version, seen := d.Version(), d.Text()
	if err := d.Push("two", b, version, raw(`[7,[0,"!"]]`), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Take(version, seen); !errors.Is(err, ErrChanged) {
		t.Fatalf("an old version: %v", err)
	}
	if _, err := d.Take(d.Version(), seen); !errors.Is(err, ErrChanged) {
		t.Fatalf("another text: %v", err)
	}
	now := d.Version()
	if text, err := d.Take(now, d.Text()); err != nil || text != "ab😀\ncd!" || !d.Empty() || d.Version() != now+1 {
		t.Fatalf("%q %v %q", text, err, d.Text())
	}
	if ups, _ := d.Since(now); len(ups) != 1 || ups[0].Client != HostClient || string(ups[0].Changes) != `[[8]]` {
		t.Fatal(ups)
	}
	// Typed while the other pressed Send: it stays, and was not sent.
	if err := d.Push("one", a, now, raw(`[4,[0,"x"],4]`), nil); err != nil || d.Text() != "x" {
		t.Fatalf("%v: %q", err, d.Text())
	}
}

func TestLog(t *testing.T) {
	d, a, b := start(t)
	for v := d.Version(); v <= keepLog+10; v = d.Version() {
		if err := d.Push("one", a, v, raw(`[7]`), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := d.Since(1); ok {
		t.Fatal("kept too much")
	}
	if ups, ok := d.Since(d.Version() - keepLog); !ok || len(ups) != keepLog {
		t.Fatal(len(ups), ok)
	}
	if err := d.Push("two", b, 1, raw(`[7]`), nil); !errors.Is(err, ErrBehind) {
		t.Fatal(err)
	}
	// And the bytes are limited, too.
	large := strings.Repeat("a", 30_000)
	for range 40 {
		if err := d.Push("one", a, d.Version(), raw(`[7,[0,"`+large+`"]]`), nil); err != nil {
			t.Fatal(err)
		}
		if err := d.Push("one", a, d.Version(), raw(`[7,[30000]]`), nil); err != nil {
			t.Fatal(err)
		}
	}
	bytes := 0
	for _, u := range d.log {
		bytes += u.size()
	}
	if bytes != d.bytes || bytes > keepBytes || len(d.log) > 2*keepBytes/30_000+2 {
		t.Fatal(bytes, d.bytes, len(d.log))
	}
}

func TestCursors(t *testing.T) {
	d, a, b := start(t)
	version := d.Version()
	push := func(owner, client string, version int, change string, cursor *Cursor) {
		t.Helper()
		var list []json.RawMessage
		if change != "" {
			list = raw(change)
		}
		if err := d.Push(owner, client, version, list, cursor); err != nil {
			t.Fatal(err)
		}
	}
	push("two", b, version, "", &Cursor{4, 7})
	push("one", a, version, `[[0,"xx"],7]`, &Cursor{2, 2})
	if got := d.Cursors(); got[a] != (Cursor{2, 2}) || got[b] != (Cursor{6, 9}) {
		t.Fatal(got)
	}
	// A cursor of an old version moves over what came since.
	push("two", b, version, "", &Cursor{4, 7})
	if got := d.Cursors()[b]; got != (Cursor{6, 9}) {
		t.Fatal(got)
	}
	d.Leave(b)
	if got := d.Cursors(); len(got) != 1 {
		t.Fatal(got)
	}
}

func TestSeats(t *testing.T) {
	d := New()
	first := d.Join("one", "")
	if d.Join("one", first) != first {
		t.Fatal("not the same ID again")
	}
	if d.Join("two", first) == first {
		t.Fatal("the ID of another owner")
	}
	// An owner that joins again and again only pushes out its own editors.
	other := d.Join("three", "")
	var mine []string
	for range 3 * maxSeats {
		mine = append(mine, d.Join("one", ""))
	}
	for _, id := range []string{other} {
		if _, ok := d.Owner(id); !ok {
			t.Fatal("another owner was pushed out")
		}
	}
	if _, ok := d.Owner(mine[0]); ok || len(d.order) > 2+maxOwnSeats || len(d.seats) != len(d.order) {
		t.Fatal(len(d.order), len(d.seats))
	}
	for i := range 3 * maxSeats {
		d.Join(fmt.Sprint("owner", i), "")
	}
	if len(d.order) != maxSeats || len(d.seats) != maxSeats {
		t.Fatal(len(d.order), len(d.seats))
	}
}

// editor is what @codemirror/collab keeps, with updates received one by one.
type editor struct {
	owner, id string
	doc       []uint16
	version   int
	unsent    []changes
	busy      int // the version that the own push reaches, or -1
	up        bool
	listening bool // the authority sends it what is new
	link      int
	lastUp    float64 // the last arrival of a message, because each direction keeps its order
	lastDown  float64
}

// receive takes one update of the authority. That the JSON of it is right is checked with JavaScript.
func (e *editor) receive(t testing.TB, u Update, set changes) {
	e.version++
	if u.Client == e.id {
		e.unsent = e.unsent[1:]
		return
	}
	var err error
	for i, mine := range e.unsent {
		var mapped changes
		if mapped, err = mapSet(mine, set, false); err != nil {
			t.Fatal(err)
		}
		if set, err = mapSet(set, mine, true); err != nil {
			t.Fatal(err)
		}
		e.unsent[i] = mapped
	}
	if e.doc, err = set.apply(e.doc); err != nil {
		t.Fatal(err)
	}
}

var atoms = []string{"a", "b", " ", "the ", "<", "\\", "\"", "\n", "é", "é", "漢", "ក្ដ", "😀", "👍🏽", "👩‍👩‍👧", "🇮🇩", "‮", "​", "\u2028", "\x00"}

// change makes a random change of whole characters.
func change(r *rand.Rand, doc []uint16) changes {
	cut := func(i int) int {
		if splits(doc, i) {
			return i - 1
		}
		return i
	}
	from := cut(r.IntN(len(doc) + 1))
	to := from
	if r.IntN(3) == 0 || len(doc) > 300 {
		to = cut(min(len(doc), from+1+r.IntN(30)))
	}
	var insert strings.Builder
	if to == from || r.IntN(2) == 0 {
		for range 1 + r.IntN(5) {
			insert.WriteString(atoms[r.IntN(len(atoms))])
		}
	}
	text := utf16.Encode([]rune(insert.String()))
	var b builder
	b.section(from, -1)
	b.section(to-from, len(text))
	b.insert(text)
	b.section(len(doc)-to, -1)
	return b.changes
}

type event struct {
	at float64
	do func()
}

// Five editors type at the same time, 200 ms away from the authority, and lose their connection now and
// then. In the end all of them have the text of the authority.
func TestEditorsAgree(t *testing.T) {
	const runs, latency, typing, pauses = 1000, 200.0, 3000.0, 1200.0
	var total struct{ updates, rebased, drops, takes int }
	for seed := range runs {
		r := rand.New(rand.NewPCG(uint64(seed), 9))
		d := New()
		var queue []event
		now := 0.0
		at := func(when float64, do func()) { queue = append(queue, event{when, do}) }
		editors := make([]*editor, 5)
		for i := range editors {
			owner := fmt.Sprint("device", i)
			editors[i] = &editor{owner: owner, id: d.Join(owner, ""), busy: -1, up: true, listening: true}
		}
		send := func(e *editor, last *float64, do func()) {
			if !e.up {
				return
			}
			link := e.link
			*last = max(*last, now+latency*(0.8+0.4*r.Float64()))
			at(*last, func() {
				if e.link == link {
					do()
				}
			})
		}
		var push func(*editor)
		receive := func(e *editor, from int, ups []Update) {
			if from > e.version {
				t.Fatalf("seed %d: a gap", seed)
			}
			own := false
			for _, u := range ups[min(e.version-from, len(ups)):] {
				own = own || u.Client == e.id
				e.receive(t, u, u.set)
			}
			// The own updates are the answer to a push.
			if own && e.version >= e.busy {
				e.busy = -1
			}
		}
		broadcast := func(from int) {
			ups, ok := d.Since(from)
			if !ok {
				t.Fatalf("seed %d: not kept", seed)
			}
			ups = slices.Clone(ups)
			total.updates += len(ups)
			for _, e := range editors {
				if e.listening {
					send(e, &e.lastDown, func() { receive(e, from, ups); push(e) })
				}
			}
		}
		push = func(e *editor) {
			if !e.up || e.busy >= 0 || len(e.unsent) == 0 {
				return
			}
			version := e.version
			var sent []json.RawMessage
			for _, c := range e.unsent[:min(len(e.unsent), MaxPush)] {
				body, _ := c.MarshalJSON()
				sent = append(sent, body)
			}
			e.busy = version + len(sent)
			send(e, &e.lastUp, func() {
				from := d.Version()
				if version != from {
					total.rebased++
				}
				if err := d.Push(e.owner, e.id, version, sent, nil); err != nil {
					t.Fatalf("seed %d: %v: %s", seed, err, sent)
				}
				broadcast(from)
			})
		}
		for _, e := range editors {
			var typeNext func()
			typeNext = func() {
				if now >= typing {
					return
				}
				// Everybody stops for a moment, so that some presses see the newest text.
				if now >= pauses && now < pauses+1000 {
					at(pauses+1000+r.Float64()*200, typeNext)
					return
				}
				c := change(r, e.doc)
				doc, err := c.apply(e.doc)
				if err != nil {
					t.Fatalf("seed %d: %v", seed, err)
				}
				e.doc, e.unsent = doc, append(e.unsent, c)
				push(e)
				at(now+r.ExpFloat64()*200, typeNext)
			}
			at(r.Float64()*200, typeNext)
			cut := func() {
				if now >= typing {
					return
				}
				// What is on its way is lost.
				e.up, e.listening, e.busy = false, false, -1
				e.link++
				total.drops++
				at(now+50+r.Float64()*1500, func() {
					e.up = true
					e.lastUp, e.lastDown = now, now
					e.busy = 1 << 30 // nothing is sent until what was missed is here
					version := e.version
					send(e, &e.lastUp, func() {
						if d.Join(e.owner, e.id) != e.id {
							t.Fatalf("seed %d: another ID", seed)
						}
						ups, ok := d.Since(version)
						if !ok {
							t.Fatalf("seed %d: not kept", seed)
						}
						ups = slices.Clone(ups)
						e.listening = true
						send(e, &e.lastDown, func() { e.busy = -1; receive(e, version, ups); push(e) })
					})
				})
			}
			at(r.ExpFloat64()*3000, cut)
		}
		var press func()
		press = func() {
			if now >= typing {
				return
			}
			e := editors[r.IntN(len(editors))]
			if e.up && len(e.unsent) == 0 && len(e.doc) > 0 {
				version, seen := e.version, string(utf16.Decode(e.doc))
				send(e, &e.lastUp, func() {
					from := d.Version()
					taken, err := d.Take(version, seen)
					if errors.Is(err, ErrChanged) {
						return
					}
					if err != nil || taken != seen {
						t.Fatalf("seed %d: took what was not seen: %v", seed, err)
					}
					total.takes++
					broadcast(from)
				})
			}
			at(now+300+r.Float64()*1500, press)
		}
		at(800, press)
		at(pauses+900, press)
		for len(queue) > 0 {
			best := 0
			for i := range queue {
				if queue[i].at < queue[best].at {
					best = i
				}
			}
			next := queue[best]
			queue = slices.Delete(queue, best, best+1)
			if now = next.at; now > typing+120_000 {
				t.Fatalf("seed %d: does not end", seed)
			}
			next.do()
		}
		for i, e := range editors {
			if len(e.unsent) != 0 {
				t.Fatalf("seed %d: editor %d has a change that was never sent", seed, i)
			}
			if !slices.Equal(e.doc, d.doc) {
				t.Fatalf("seed %d: editor %d has %q, the authority %q", seed, i, string(utf16.Decode(e.doc)), d.Text())
			}
		}
	}
	t.Logf("%d runs: %+v", runs, total)
	if total.rebased == 0 || total.drops == 0 || total.takes == 0 {
		t.Fatal("the runs did not have all of it", total)
	}
}

// Single cases with the results of ChangeSet, written by testdata/equivalence.mjs. They are checked
// without Node.js.
func TestCases(t *testing.T) {
	body, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Doc, Result       string
		A, B, AOverB      json.RawMessage
		BOverA            json.RawMessage
		Positions, Mapped []int
	}
	if err := json.Unmarshal(body, &cases); err != nil || len(cases) < 100 {
		t.Fatal(len(cases), err)
	}
	for i, c := range cases {
		doc := utf16.Encode([]rune(c.Doc))
		a, errA := parse(c.A, len(doc))
		b, errB := parse(c.B, len(doc))
		if errA != nil || errB != nil {
			t.Fatal(i, errA, errB)
		}
		aOverB, errA := mapSet(a, b, false)
		bOverA, errB := mapSet(b, a, true)
		if errA != nil || errB != nil {
			t.Fatal(i, errA, errB)
		}
		for name, pair := range map[string]struct {
			got  changes
			want json.RawMessage
		}{"a": {a, c.A}, "b": {b, c.B}, "a over b": {aOverB, c.AOverB}, "b over a": {bOverA, c.BOverA}} {
			if got, _ := pair.got.MarshalJSON(); !sameJSON(t, got, pair.want) {
				t.Fatalf("case %d, %s: %s, not %s", i, name, got, pair.want)
			}
		}
		after, err := b.apply(doc)
		if err != nil {
			t.Fatal(i, err)
		}
		if after, err = aOverB.apply(after); err != nil || string(utf16.Decode(after)) != c.Result {
			t.Fatalf("case %d: %q, %v", i, string(utf16.Decode(after)), err)
		}
		for j, pos := range c.Positions {
			if got := a.mapPos(pos); got != c.Mapped[j] {
				t.Fatalf("case %d: position %d is at %d, not %d", i, pos, got, c.Mapped[j])
			}
		}
	}
}

// sameJSON compares two values. JSON.stringify and Go escape differently.
func sameJSON(t testing.TB, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := errors.Join(json.Unmarshal(a, &x), json.Unmarshal(b, &y)); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%#v", x) == fmt.Sprintf("%#v", y)
}

// FuzzParse feeds the decoder with anything. What it accepts, it must write in a form that it reads
// again.
func FuzzParse(f *testing.F) {
	for _, s := range []string{`[7]`, `[[0,"a","b"],7]`, `[2,[2],3]`, `[1,[0,"x"],[1],[2,"😀"],3]`, `[[7]]`, `[3,[1,"\ud83d"],3]`, `[0,[0],7]`, `[[0,""],7]`, `[]`} {
		f.Add([]byte(s), 7)
	}
	f.Fuzz(func(t *testing.T, body []byte, length int) {
		if length < 0 || length > 1<<20 {
			return
		}
		c, err := parse(body, length)
		if err != nil {
			return
		}
		if c.length() != length || c.newLength() < 0 {
			t.Fatal(c.length(), c.newLength())
		}
		written, err := c.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		again, err := parse(written, length)
		if err != nil {
			t.Fatalf("%s: %v", written, err)
		}
		if second, _ := again.MarshalJSON(); string(second) != string(written) {
			t.Fatalf("%s became %s", written, second)
		}
		for i := range c.sections {
			if i%2 == 1 && c.sections[i] >= 0 && len(c.text(i/2)) != c.sections[i] {
				t.Fatal("the text does not have the length of its section", c.sections)
			}
		}
	})
}

// FuzzPush feeds the authority with anything. It must not panic or hang, and must keep the draft if it
// refuses.
func FuzzPush(f *testing.F) {
	for _, s := range []string{`[7]`, `[[0,"a","b"],7]`, `[2,[2],3]`, `[1,[0,"x"],[1],[2,"😀"],3]`, `[[7]]`, `[3,[1,"\ud83d"],3]`, `[0,[0],7]`} {
		f.Add(s, s, 1)
	}
	f.Fuzz(func(t *testing.T, first, second string, version int) {
		d, _, b := start(t)
		if err := d.Push("two", b, 1, raw(`[1,[0,"yz"],6]`), nil); err != nil {
			t.Fatal(err)
		}
		c := d.Join("three", "")
		text := d.Text()
		if err := d.Push("three", c, version%3, raw(first, second), &Cursor{0, 0}); err != nil && d.Text() != text {
			t.Fatal("changed after", err)
		}
		for _, u := range d.log {
			if !json.Valid(u.Changes) {
				t.Fatalf("broken: %s", u.Changes)
			}
		}
		if !slices.Equal(utf16.Encode([]rune(d.Text())), d.doc) {
			t.Fatalf("half of a pair: %q", d.Text())
		}
	})
}

// A text that was taken and not sent goes back to the start, and every editor gets it like any change.
func TestRestore(t *testing.T) {
	d, a, _ := start(t)
	taken, err := d.Take(d.Version(), d.Text())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ written, want string }{{"", taken}, {"new 😀", taken + "\nnew 😀"}} {
		if c.written != "" {
			if _, err := d.Take(d.Version(), d.Text()); err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(c.written)
			if err := d.Push("one", a, d.Version(), raw(`[[0,`+string(body)+`]]`), nil); err != nil {
				t.Fatal(err)
			}
		}
		before, version := d.doc, d.Version()
		d.Restore(taken)
		ups, ok := d.Since(version)
		if d.Text() != c.want || !ok || len(ups) != 1 || ups[0].Client != HostClient {
			t.Fatalf("%q %v", d.Text(), ups)
		}
		// What an editor reads from the JSON gives the same text.
		set, err := parse(ups[0].Changes, len(before))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := set.apply(before); err != nil || string(utf16.Decode(got)) != c.want {
			t.Fatalf("%q %v", string(utf16.Decode(got)), err)
		}
	}
}
