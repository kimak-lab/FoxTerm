package session

import (
	"strings"
	"unicode"
)

const (
	nonJoiner = 0x200c
	joiner    = 0x200d
	asText    = 0xfe0e // shows the character before it as text
	asEmoji   = 0xfe0f // or as an emoji
	keycap    = 0x20e3
)

// DropHidden removes characters that do not show, or that change the order of the ones around them.
// Text can be hidden in them that a reader misses, and an AI CLI still follows. What some languages and
// emoji need stays, but only where it can have an effect.
func DropHidden(text string) string {
	runes := []rune(text)
	var out strings.Builder
	// last is the last one that was kept, and letter the last one that is not a mark on another.
	var last, letter rune
	for i, r := range runes {
		next := rune(0)
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		keep := !isHidden(r)
		switch {
		case r == nonJoiner:
			keep = joins(letter) && joins(next) && last != joiner && last != nonJoiner
		case r == joiner:
			keep = joins(letter) && joins(next) && last != joiner && last != nonJoiner ||
				(unicode.Is(emoji, last) || last == asEmoji) && unicode.Is(emoji, next)
		case r == asText || r == asEmoji:
			keep = unicode.Is(emoji, last) || next == keycap && strings.ContainsRune("0123456789#*", last)
		case r >= 0x180b && r <= 0x180d || r == 0x180f:
			keep = unicode.Is(unicode.Mongolian, last)
		}
		if !keep {
			continue
		}
		out.WriteRune(r)
		last = r
		if !unicode.Is(unicode.Mn, r) {
			letter = r
		}
	}
	return out.String()
}

func isHidden(r rune) bool {
	if unicode.Is(unicode.Prepended_Concatenation_Mark, r) {
		return false // signs of Arabic and other scripts, which show
	}
	return r >= 0xe0000 && r <= 0xe0fff || unicode.In(r, unicode.Cf, unicode.Bidi_Control, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// joins reports whether r is of a script in which a joiner changes how the letters look.
func joins(r rune) bool {
	return unicode.In(r, unicode.Arabic, unicode.Syriac, unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya,
		unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Khmer, unicode.Myanmar)
}

// emoji are the characters that can be shown as text or as an emoji, and all emoji after them. Lines,
// bullets, and most arrows are not among them: a selector after those would not show.
var emoji = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0xa9, Hi: 0xa9, Stride: 1}, {Lo: 0xae, Hi: 0xae, Stride: 1}, {Lo: 0x203c, Hi: 0x203c, Stride: 1}, {Lo: 0x2049, Hi: 0x2049, Stride: 1},
		{Lo: 0x2122, Hi: 0x2122, Stride: 1}, {Lo: 0x2139, Hi: 0x2139, Stride: 1}, {Lo: 0x2194, Hi: 0x2199, Stride: 1}, {Lo: 0x21a9, Hi: 0x21aa, Stride: 1},
		{Lo: 0x231a, Hi: 0x231b, Stride: 1}, {Lo: 0x2328, Hi: 0x2328, Stride: 1}, {Lo: 0x23cf, Hi: 0x23cf, Stride: 1}, {Lo: 0x23e9, Hi: 0x23f3, Stride: 1},
		{Lo: 0x23f8, Hi: 0x23fa, Stride: 1}, {Lo: 0x24c2, Hi: 0x24c2, Stride: 1}, {Lo: 0x25aa, Hi: 0x25ab, Stride: 1}, {Lo: 0x25b6, Hi: 0x25b6, Stride: 1},
		{Lo: 0x25c0, Hi: 0x25c0, Stride: 1}, {Lo: 0x25fb, Hi: 0x25fe, Stride: 1}, {Lo: 0x2600, Hi: 0x27bf, Stride: 1}, {Lo: 0x2934, Hi: 0x2935, Stride: 1},
		{Lo: 0x2b05, Hi: 0x2b07, Stride: 1}, {Lo: 0x2b1b, Hi: 0x2b1c, Stride: 1}, {Lo: 0x2b50, Hi: 0x2b50, Stride: 1}, {Lo: 0x2b55, Hi: 0x2b55, Stride: 1},
		{Lo: 0x3030, Hi: 0x3030, Stride: 1}, {Lo: 0x303d, Hi: 0x303d, Stride: 1}, {Lo: 0x3297, Hi: 0x3297, Stride: 1}, {Lo: 0x3299, Hi: 0x3299, Stride: 1},
	},
	R32:         []unicode.Range32{{Lo: 0x1f000, Hi: 0x1faff, Stride: 1}},
	LatinOffset: 2,
}
