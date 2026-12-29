// Package shared is the authority of a draft that several editors write together with
// @codemirror/collab. It orders their changes, keeps the text, and knows nothing about the network or
// about who may do what.
//
// An editor bases its changes on the version that it has. The authority maps them over what it has
// accepted since then, one update after the other. The editors have to receive the updates one by one,
// too: the result of a mapping depends on how the changes were grouped.
//
// What editors send is not trusted. Changes are JSON of ChangeSet, and have to reach Push as the bytes
// that the editor wrote: in a Go string, half of a surrogate pair would silently become another text.
package shared

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// MaxRunes is only a safety limit. The editor and sending use session.MaxDraft, which two large
	// pastes at the same time can exceed.
	MaxRunes = 40_000
	// MaxPush is how many updates, and MaxPushBytes how much JSON of changes, one push can have.
	MaxPush      = 200
	MaxPushBytes = 256 << 10
	// maxWork is how many sections mapping one push can go through, so that it takes well under a second.
	maxWork = 200_000
	// keepLog is how many updates an editor can be behind, and keepBytes how much memory they can take.
	keepLog   = 2000
	keepBytes = 512 << 10
	// maxSeats is how many editors are known, and maxOwnSeats how many of them of one owner.
	maxSeats    = 64
	maxOwnSeats = 8
	// HostClient is the client of the updates that the authority makes itself. No editor gets this ID.
	HostClient = "host"
)

var (
	// ErrInvalid is what an editor that follows the protocol never sends.
	ErrInvalid = errors.New("The change to the draft is not valid.")
	// ErrBehind means that the editor has to open the draft again. It keeps its unsent text aside.
	ErrBehind = errors.New("The draft has to be opened again.")
	ErrLong   = errors.New("The draft would be too long.")
	// ErrChanged means that the draft is not what the user saw.
	ErrChanged = errors.New("The draft has changed. Look at it again.")
)

// Update is one entry of the log, and what every editor receives.
type Update struct {
	// Client is the editor that made it, or HostClient.
	Client string
	// Changes is what ChangeSet.toJSON would write.
	Changes json.RawMessage
	set     changes
}

// size is about what an update takes in memory, and in a message.
func (u Update) size() int { return len(u.Changes) + 8*len(u.set.sections) }

// Cursor is a selection of an editor, in the text at the version of the draft.
type Cursor struct {
	Anchor, Head int
}

type seat struct {
	owner   string // who the client ID was given to
	own     int    // the version after its last update
	present bool   // it has joined, and not left
	cursor  *Cursor
}

// Draft is one shared draft. The caller has to keep two calls from running at the same time.
type Draft struct {
	// ID tells drafts apart. While it is the same, the version never goes back.
	ID    string
	doc   []uint16
	log   []Update
	first int // version of log[0]
	bytes int
	seats map[string]*seat
	order []string // the client IDs, the oldest first
}

func New() *Draft { return &Draft{ID: rand.Text(), seats: map[string]*seat{}} }

// Version is how many updates the draft has had.
func (d *Draft) Version() int { return d.first + len(d.log) }

func (d *Draft) Text() string { return string(utf16.Decode(d.doc)) }

func (d *Draft) Empty() bool { return len(d.doc) == 0 }

// Join returns the client ID of an editor: the one that it had, if that was given to the same owner, or
// a new one. An editor never chooses an ID, so it cannot write in the name of another one.
func (d *Draft) Join(owner, client string) string {
	if s := d.seats[client]; s != nil && s.owner == owner {
		s.present = true
		return client
	}
	d.makeRoom(owner)
	client = rand.Text()[:10]
	d.seats[client] = &seat{owner: owner, present: true}
	d.order = append(d.order, client)
	return client
}

// makeRoom forgets an editor if there are too many. One owner cannot push out the editors of others
// unless all places are taken.
func (d *Draft) makeRoom(owner string) {
	own := 0
	for _, s := range d.seats {
		if s.owner == owner {
			own++
		}
	}
	mine := own >= maxOwnSeats
	if !mine && len(d.order) < maxSeats {
		return
	}
	of := func(id string) bool { return !mine || d.seats[id].owner == owner }
	// One that has left, if there is one.
	i := slices.IndexFunc(d.order, func(id string) bool { return of(id) && !d.seats[id].present })
	if i < 0 {
		i = slices.IndexFunc(d.order, of)
	}
	delete(d.seats, d.order[i])
	d.order = slices.Delete(d.order, i, i+1)
}

// Leave removes the cursor of an editor. Its ID stays, for when it comes back.
func (d *Draft) Leave(client string) {
	if s := d.seats[client]; s != nil {
		s.cursor, s.present = nil, false
	}
}

// Forget removes the editors of an owner, who may not see what was in the draft meanwhile when they come back.
func (d *Draft) Forget(owner string) {
	gone := func(client string) bool { return d.seats[client].owner == owner }
	for _, client := range d.order {
		if gone(client) {
			defer delete(d.seats, client)
		}
	}
	d.order = slices.DeleteFunc(d.order, gone)
}

// Owner returns who a client ID was given to.
func (d *Draft) Owner(client string) (string, bool) {
	s := d.seats[client]
	if s == nil {
		return "", false
	}
	return s.owner, true
}

// Since returns the updates after a version, or false if they are not kept, so that the editor needs the
// whole text. The caller must not change them.
func (d *Draft) Since(version int) ([]Update, bool) {
	if version < d.first || version > d.Version() {
		return nil, false
	}
	return d.log[version-d.first:], true
}

func (d *Draft) lengthAt(version int) int {
	if version == d.Version() {
		return len(d.doc)
	}
	return d.log[version-d.first].set.length()
}

// Push takes the updates of an editor that are based on version, and maps them over what was accepted
// since then. raw has the changes of each update as JSON, and can be empty to only move the cursor.
// cursor is the selection after the updates, or nil. It is all or nothing.
func (d *Draft) Push(owner, client string, version int, raw []json.RawMessage, cursor *Cursor) error {
	s := d.seats[client]
	switch {
	case s == nil:
		return ErrBehind
	case s.owner != owner || version > d.Version() || len(raw) > MaxPush:
		return ErrInvalid
	// Or it has not seen its own updates, so these could be the same ones again.
	case version < d.first || version < s.own:
		return ErrBehind
	}
	size := 0
	for _, r := range raw {
		if size += len(r); size > MaxPushBytes {
			return ErrInvalid
		}
	}
	length := d.lengthAt(version)
	sets := make([]changes, len(raw))
	mine := 0
	for i, r := range raw {
		c, err := parse(r, length)
		if err != nil {
			return ErrInvalid
		}
		length, sets[i] = c.newLength(), c
		mine += len(c.sections) / 2
	}
	if cursor != nil && (min(cursor.Anchor, cursor.Head) < 0 || max(cursor.Anchor, cursor.Head) > length) {
		return ErrInvalid
	}
	behind := d.log[version-d.first:]
	theirs := 0
	for _, u := range behind {
		theirs += len(u.set.sections) / 2
	}
	// Mapping would hold up the others. The editor catches up, and maps them itself.
	if mine*len(behind)+theirs*len(sets) > maxWork {
		return ErrBehind
	}
	if cursor != nil {
		c := *cursor
		cursor = &c
	}
	for _, accepted := range behind {
		other := accepted.set
		for i := range sets {
			mapped, err := mapSet(sets[i], other, false)
			if err != nil {
				return ErrInvalid
			}
			if other, err = mapSet(other, sets[i], true); err != nil {
				return ErrInvalid
			}
			sets[i] = mapped
		}
		if cursor != nil {
			cursor = &Cursor{other.mapPos(cursor.Anchor), other.mapPos(cursor.Head)}
		}
	}
	doc := d.doc
	for _, c := range sets {
		var err error
		if doc, err = c.apply(doc); err != nil {
			return ErrInvalid
		}
	}
	if len(doc) > MaxRunes && len(doc) > len(d.doc) && utf8.RuneCountInString(string(utf16.Decode(doc))) > MaxRunes {
		return ErrLong
	}
	ups := make([]Update, len(sets))
	for i, c := range sets {
		body, err := c.MarshalJSON()
		if err != nil {
			return err
		}
		ups[i] = Update{Client: client, Changes: body, set: c}
	}
	d.doc = doc
	for _, u := range ups {
		d.append(u)
	}
	if len(ups) > 0 {
		s.own = d.Version()
	}
	if cursor != nil {
		s.cursor = cursor
	}
	return nil
}

// append adds an update that doc has already, and moves the cursors.
func (d *Draft) append(u Update) {
	for _, s := range d.seats {
		if c := s.cursor; c != nil {
			s.cursor = &Cursor{u.set.mapPos(c.Anchor), u.set.mapPos(c.Head)}
		}
	}
	d.log = append(d.log, u)
	d.bytes += u.size()
	for len(d.log) > keepLog || d.bytes > keepBytes {
		d.bytes -= d.log[0].size()
		d.log[0] = Update{} // so that the memory is free
		d.log = d.log[1:]
		d.first++
	}
}

// Take empties the draft and returns its text, if the draft is what the user saw: the version and all of
// the text of their editor. It is for sending and clearing. The emptying is an update like the others,
// so what is typed at the same time stays in the draft, and is not part of the text.
func (d *Draft) Take(version int, seen string) (string, error) {
	text := d.Text()
	if version != d.Version() || seen != text {
		return "", ErrChanged
	}
	if n := len(d.doc); n > 0 {
		c := changes{sections: []int{n, 0}}
		body, err := c.MarshalJSON()
		if err != nil {
			return "", err
		}
		d.doc = nil
		d.append(Update{Client: HostClient, Changes: body, set: c})
	}
	return text, nil
}

// Restore puts a text that was taken back at the start of the draft, because it was not sent after all.
// What was written since follows on a new line.
func (d *Draft) Restore(text string) {
	ins := utf16.Encode([]rune(text))
	if len(ins) == 0 {
		return
	}
	n := len(d.doc)
	if n > 0 {
		ins = append(ins, '\n')
	}
	c := changes{sections: []int{0, len(ins)}, inserted: [][]uint16{ins}}
	if n > 0 {
		c.sections = append(c.sections, n, -1)
	}
	body, err := c.MarshalJSON()
	if err != nil {
		return
	}
	d.doc = append(slices.Clone(ins), d.doc...)
	d.append(Update{Client: HostClient, Changes: body, set: c})
}

// Cursors returns the selections at the current version, by client ID.
func (d *Draft) Cursors() map[string]Cursor {
	out := map[string]Cursor{}
	for id, s := range d.seats {
		if s.cursor != nil {
			out[id] = *s.cursor
		}
	}
	return out
}
