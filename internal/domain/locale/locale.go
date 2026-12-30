// Package locale is the language that the app shows to the user. Only the window, its notifications, and its tray use it:
// what agents, other computers, and logs get stays English.
//
// English is the key of every text, so that code reads as it did before, and a text without a translation shows in
// English. The page has its own catalog, see frontend/src/lib/domain/i18n.
package locale

import (
	"fmt"
	"strings"
)

// Lang is a language of the app, or the choice to follow the system.
type Lang string

const (
	// System follows the language of the system. It is a choice, not a language that texts are in.
	System     Lang = "system"
	English    Lang = "en"
	Indonesian Lang = "id"
)

// Valid reports whether the user can choose l.
func (l Lang) Valid() bool { return l == System || l == English || l == Indonesian }

// FromTag returns the language of the app for a tag of a system, such as "id_ID.UTF-8" or "en-US". It is English for
// every language that the app does not have.
func FromTag(tag string) Lang {
	language, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(tag), "-", "_"), "_")
	language, _, _ = strings.Cut(language, ".")
	// "in" is what Java and old systems call Indonesian.
	if language == "id" || language == "in" {
		return Indonesian
	}
	return English
}

// Resolve returns the language to show: the one that the user has chosen, or the one of the system with this tag.
func Resolve(choice Lang, systemTag string) Lang {
	if choice == English || choice == Indonesian {
		return choice
	}
	return FromTag(systemTag)
}

// T returns the text in the language l, with args put in as fmt.Sprintf does. A translation can put them in another
// order with %[2]s.
func T(l Lang, english string, args ...any) string {
	text := english
	if l == Indonesian {
		if translated, ok := indonesian[english]; ok {
			text = translated
		}
	}
	if len(args) == 0 {
		return text
	}
	return fmt.Sprintf(text, args...)
}

// Has reports whether there is a translation of the text, for the tests.
func Has(english string) bool {
	_, ok := indonesian[english]
	return ok
}
