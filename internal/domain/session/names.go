package session

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const maxName = 32

var (
	nameRE  = regexp.MustCompile(NamePattern)
	modelRE = regexp.MustCompile(ModelPattern)
	notSlug = regexp.MustCompile(`[^a-z0-9]+`)

	errName = errors.New("Names may only contain lowercase letters, digits, and hyphens, up to 32 characters.")
)

// CheckName checks the name of a project or a terminal.
func CheckName(name string) error {
	if !nameRE.MatchString(name) {
		return errName
	}
	return nil
}

// ValidModel reports whether this can be a model alias or ID.
func ValidModel(model string) bool { return modelRE.MatchString(model) }

// Slug turns the name of a folder into one for a project, or returns "" if nothing is left of it.
func Slug(name string) string {
	base := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	return strings.TrimRight(base[:min(len(base), maxName)], "-")
}

// FreeName appends a number to base if the name is already taken.
func FreeName(base string, taken func(string) bool) string {
	name := base
	for n := 2; taken(name); n++ {
		suffix := "-" + strconv.Itoa(n)
		name = strings.TrimRight(base[:min(len(base), maxName-len(suffix))], "-") + suffix
	}
	return name
}

// ChosenName returns the name of a terminal, or "" if it is one that FreeName makes from its kind.
func ChosenName(kind Kind, name string) string {
	rest, ok := strings.CutPrefix(name, string(kind))
	if !ok {
		return name
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(rest, "-")); rest == "" || err == nil && n > 1 && rest == "-"+strconv.Itoa(n) {
		return ""
	}
	return name
}

// RenameTile returns a copy, because the UI may still be reading the old layout. A tile that already
// has the new name is left over from a closed terminal, so it is dropped.
func RenameTile(rows []Row, from, to string) []Row {
	out := slices.Clone(rows)
	for i, r := range out {
		out[i].Tiles = slices.DeleteFunc(slices.Clone(r.Tiles), func(t Tile) bool { return t.Name == to })
		for j := range out[i].Tiles {
			if out[i].Tiles[j].Name == from {
				out[i].Tiles[j].Name = to
			}
		}
	}
	return out
}
