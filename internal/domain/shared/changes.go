// This file is a port of parts of ChangeSet of @codemirror/state 6.7.6 (src/change.ts).
// Copyright (C) 2018-2021 by Marijn Haverbeke and others, under the MIT license, see
// THIRD_PARTY_NOTICES.md.

package shared

// What the authority needs of a ChangeSet: reading and writing the JSON form, applying, and mapping over
// another change. Positions count UTF-16 code units, and a line break is one unit. The functions keep the
// names of the JavaScript ones, so that they can be compared.

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// changes has pairs of sections, as ChangeDesc does: the length in the old document, and -1 if that
// stays, or the length of what replaces it.
type changes struct {
	sections []int
	// inserted[i] is the text of section i. It can be shorter than the sections.
	inserted [][]uint16
}

var errChange = errors.New("invalid change")

func (c changes) length() (n int) {
	for i := 0; i < len(c.sections); i += 2 {
		n += c.sections[i]
	}
	return n
}

func (c changes) newLength() (n int) {
	for i := 0; i < len(c.sections); i += 2 {
		if ins := c.sections[i+1]; ins < 0 {
			n += c.sections[i]
		} else {
			n += ins
		}
	}
	return n
}

func (c changes) text(i int) []uint16 {
	if i < len(c.inserted) {
		return c.inserted[i]
	}
	return nil
}

// parse reads the JSON of one ChangeSet for a document of the given length. It is stricter than
// ChangeSet.fromJSON: it refuses what the editor never writes and what this side could not keep as it is.
func parse(raw []byte, length int) (changes, error) {
	var out builder
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || parts == nil {
		return changes{}, errChange
	}
	left := length
	for _, part := range parts {
		if len(part) == 0 {
			return changes{}, errChange
		}
		n, ins := 0, -1
		var text []uint16
		if part[0] != '[' {
			var err error
			if n, err = number(part); err != nil || n == 0 {
				return changes{}, errChange
			}
		} else {
			var items []json.RawMessage
			if json.Unmarshal(part, &items) != nil || len(items) == 0 {
				return changes{}, errChange
			}
			var err error
			if n, err = number(items[0]); err != nil {
				return changes{}, errChange
			}
			for j, item := range items[1:] {
				line, err := str(item)
				if err != nil || strings.ContainsAny(line, "\r\n") {
					return changes{}, errChange
				}
				if j > 0 {
					text = append(text, '\n')
				}
				text = append(text, utf16.Encode([]rune(line))...)
			}
			if ins = len(text); n == 0 && ins == 0 {
				return changes{}, errChange
			}
		}
		if n > left {
			return changes{}, errChange
		}
		left -= n
		// Sections of one kind that follow each other become one, as ChangeSet writes them.
		out.section(n, ins)
		out.insert(text)
	}
	if left != 0 {
		return changes{}, errChange
	}
	return out.changes, nil
}

func number(raw []byte) (int, error) {
	n, err := strconv.ParseUint(string(raw), 10, 31)
	return int(n), err
}

// str reads a JSON string. encoding/json turns half of a surrogate pair and bytes that are not UTF-8
// into U+FFFD without saying so, and the sender would then keep another text than everybody else, so
// both are refused.
func str(raw []byte) (string, error) {
	if len(raw) < 2 || raw[0] != '"' || !utf8.Valid(raw) {
		return "", errChange
	}
	for rest := raw; ; {
		i := bytes.IndexByte(rest, '\\')
		if i < 0 || i+1 >= len(rest) {
			break
		}
		if rest[i+1] != 'u' {
			rest = rest[i+2:]
			continue
		}
		r := escape(rest[i:])
		rest = rest[i+2:]
		if r >= 0xdc00 && r < 0xe000 {
			return "", errChange
		}
		if r >= 0xd800 && r < 0xdc00 {
			// The 4 digits, and then the other half.
			low := escape(rest[min(4, len(rest)):])
			if low < 0xdc00 || low >= 0xe000 {
				return "", errChange
			}
			rest = rest[10:]
		}
	}
	var s string
	err := json.Unmarshal(raw, &s)
	return s, err
}

// escape returns the code unit of the \uXXXX at the start of b, or -1.
func escape(b []byte) int {
	if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
		return -1
	}
	n, err := strconv.ParseUint(string(b[2:6]), 16, 16)
	if err != nil {
		return -1
	}
	return int(n)
}

// MarshalJSON writes what ChangeSet.toJSON would.
func (c changes) MarshalJSON() ([]byte, error) {
	parts := make([]any, 0, len(c.sections)/2)
	for i := 0; i < len(c.sections); i += 2 {
		n, ins := c.sections[i], c.sections[i+1]
		switch {
		case ins < 0:
			parts = append(parts, n)
		case ins == 0:
			parts = append(parts, []any{n})
		default:
			part := []any{n}
			for _, line := range strings.Split(string(utf16.Decode(c.text(i/2))), "\n") {
				part = append(part, line)
			}
			parts = append(parts, part)
		}
	}
	return json.Marshal(parts)
}

// splits reports whether position i is in the middle of a surrogate pair.
func splits(doc []uint16, i int) bool {
	return i > 0 && i < len(doc) && doc[i]&0xfc00 == 0xdc00 && doc[i-1]&0xfc00 == 0xd800
}

// apply returns a new document. Every section has to begin and end between characters, also where two
// of them meet: what another client inserts there would come between the halves of a pair.
func (c changes) apply(doc []uint16) ([]uint16, error) {
	if c.length() != len(doc) {
		return nil, errChange
	}
	out := make([]uint16, 0, c.newLength())
	pos := 0
	for i := 0; i < len(c.sections); i += 2 {
		n, ins := c.sections[i], c.sections[i+1]
		if ins < 0 {
			out = append(out, doc[pos:pos+n]...)
		} else {
			if splits(doc, pos) || splits(doc, pos+n) {
				return nil, errChange
			}
			out = append(out, c.text(i/2)...)
		}
		pos += n
	}
	return out, nil
}

// mapPos is ChangeDesc.mapPos with the default side, for cursors.
func (c changes) mapPos(pos int) int {
	a, b := 0, 0
	for i := 0; i < len(c.sections); i += 2 {
		n, ins := c.sections[i], c.sections[i+1]
		end := a + n
		if ins < 0 {
			if end > pos {
				return b + (pos - a)
			}
			b += n
		} else {
			if end > pos || end == pos && n == 0 {
				return b // pos == a, or the side before
			}
			b += ins
		}
		a = end
	}
	return b
}

type builder struct{ changes }

// section is addSection.
func (b *builder) section(length, ins int) {
	if length == 0 && ins <= 0 {
		return
	}
	last := len(b.sections) - 2
	switch {
	case last >= 0 && ins <= 0 && ins == b.sections[last+1]:
		b.sections[last] += length
	case last >= 0 && length == 0 && b.sections[last] == 0:
		b.sections[last+1] += ins
	default:
		b.sections = append(b.sections, length, ins)
	}
}

// insert is addInsert. It is called after section, for the text of the last one.
func (b *builder) insert(value []uint16) {
	if len(value) == 0 {
		return
	}
	index := (len(b.sections) - 2) >> 1
	if index < len(b.inserted) {
		b.inserted[index] = append(b.inserted[index], value...)
		return
	}
	for len(b.inserted) < index {
		b.inserted = append(b.inserted, nil)
	}
	// Clipped, so that what is added later does not write into what this belongs to.
	b.inserted = append(b.inserted, slices.Clip(value))
}

type iter struct {
	set            changes
	i, length, ins int
}

func (s *iter) next() {
	if s.i < len(s.set.sections) {
		s.length, s.ins = s.set.sections[s.i], s.set.sections[s.i+1]
		s.i += 2
		return
	}
	s.length, s.ins = 0, -2
}

func (s *iter) done() bool { return s.ins == -2 }

func (s *iter) text() []uint16 { return s.set.text((s.i - 2) >> 1) }

func (s *iter) forward(n int) {
	if n == s.length {
		s.next()
		return
	}
	s.length -= n
}

// mapSet returns a as a change of the document after b. Both start with the same document. With before,
// what a inserts comes before what b inserts at the same place. Only the sections of b matter.
func mapSet(a, b changes, before bool) (changes, error) {
	var out builder
	x, y := &iter{set: a}, &iter{set: b}
	x.next()
	y.next()
	// off is 0 at the start of a section of x. The offset is only compared with 0.
	off := 0
	forward := func(n int) {
		if n == x.length {
			x.next()
			off = 0
			return
		}
		x.length -= n
		off += n
	}
	for inserted := -1; ; {
		switch {
		case x.done() && y.length > 0 || y.done() && x.length > 0:
			return changes{}, errChange
		case x.ins == -1 && y.ins == -1:
			n := min(x.length, y.length)
			out.section(n, -1)
			forward(n)
			y.forward(n)
		case y.ins >= 0 && (x.ins < 0 || inserted == x.i || off == 0 && (y.length < x.length || y.length == x.length && !before)):
			n := y.length
			out.section(y.ins, -1)
			for n > 0 {
				piece := min(x.length, n)
				if x.ins >= 0 && inserted < x.i && x.length <= piece {
					out.section(0, x.ins)
					out.insert(x.text())
					inserted = x.i
				}
				forward(piece)
				n -= piece
				if piece == 0 && x.done() {
					return changes{}, errChange
				}
			}
			y.next()
		case x.ins >= 0:
			n, left := 0, x.length
		scan:
			for left > 0 {
				switch {
				case y.ins == -1:
					piece := min(left, y.length)
					n += piece
					left -= piece
					y.forward(piece)
				case y.ins == 0 && y.length < left:
					left -= y.length
					y.next()
				default:
					break scan
				}
			}
			if inserted < x.i {
				out.section(n, x.ins)
				out.insert(x.text())
			} else {
				out.section(n, 0)
			}
			inserted = x.i
			forward(x.length - left)
		case x.done() && y.done():
			return out.changes, nil
		default:
			return changes{}, errChange
		}
	}
}
