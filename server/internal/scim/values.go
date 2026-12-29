package scim

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"foxterm/server/internal/orgs"
)

const (
	userSchema  = "urn:ietf:params:scim:schemas:core:2.0:User"
	groupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"
)

// short is the name of an attribute as this package compares it: in small letters, and without the schema in front of it.
func short(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, s := range []string{userSchema, groupSchema} {
		name = strings.TrimPrefix(name, strings.ToLower(s)+":")
	}
	return name
}

// filter reads the only kind that there is here: a name, eq, and a text.
func filter(s string) (by, value string, err error) {
	name, op, value, ok := compare(s)
	by, known := map[string]string{"username": orgs.ByUserName, "externalid": orgs.ByExternal, "displayname": orgs.ByDisplay}[name]
	if !ok || op != "eq" || !known {
		return "", "", invalid("invalidFilter", `Only filters like userName eq "x" work here, with userName, externalId, or displayName.`)
	}
	return by, value, nil
}

func compare(s string) (name, op, value string, ok bool) {
	name, rest, _ := strings.Cut(strings.TrimSpace(s), " ")
	op, rest, _ = strings.Cut(strings.TrimSpace(rest), " ")
	d := json.NewDecoder(strings.NewReader(rest))
	var v any
	if d.Decode(&v) != nil || d.More() || d.InputOffset() != int64(len(strings.TrimRight(rest, " "))) {
		return "", "", "", false
	}
	switch v := v.(type) {
	case string:
		value = v
	case bool:
		value = map[bool]string{true: "true", false: "false"}[v]
	default:
		return "", "", "", false
	}
	return short(name), strings.ToLower(op), value, clean(value)
}

// inside splits a path such as emails[type eq "work"].value. Without brackets, the filter is empty.
func inside(path string) (name, filter, sub string, ok bool) {
	name, rest, brackets := strings.Cut(path, "[")
	if !brackets {
		return short(name), "", "", true
	}
	i := strings.LastIndex(rest, "]")
	if i < 0 || strings.TrimSpace(rest[:i]) == "" {
		return "", "", "", false
	}
	sub = rest[i+1:]
	if sub != "" && !strings.HasPrefix(sub, ".") {
		return "", "", "", false
	}
	return short(name), rest[:i], strings.ToLower(strings.TrimPrefix(sub, ".")), true
}

// null says that there is no value: RFC 7643 treats null and an empty list the same as a missing one.
func null(v json.RawMessage) bool {
	v = bytes.TrimSpace(v)
	return len(v) == 0 || string(v) == "null"
}

// single unpacks a list with one entry of the form {"value": x}, which is how Entra has written single values.
func single(v json.RawMessage) json.RawMessage {
	var l []struct {
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(v, &l) == nil && len(l) == 1 && l[0].Value != nil {
		return l[0].Value
	}
	return v
}

func text(v json.RawMessage) (s string, err error) {
	if null(v) {
		return "", nil
	}
	if json.Unmarshal(single(v), &s) != nil || !clean(s) {
		return "", invalid("invalidValue", "A text was expected.")
	}
	return s, nil
}

// truth also takes "True" and "False" as text, which Entra sends. Anything else is an error: nobody is active by mistake.
func truth(v json.RawMessage) (bool, error) {
	v = single(v)
	var b bool
	var s string
	switch {
	case null(v):
	case json.Unmarshal(v, &b) == nil:
		return b, nil
	case json.Unmarshal(v, &s) == nil && strings.EqualFold(s, "true"):
		return true, nil
	case json.Unmarshal(v, &s) == nil && strings.EqualFold(s, "false"):
		return false, nil
	}
	return false, invalid("invalidValue", "active must be true or false.")
}

type fields map[string]json.RawMessage

func (f fields) sorted() []string { return slices.Sorted(maps.Keys(f)) }

// parse reads an object. The names of attributes may be in small or capital letters, and the same one may be there only once.
func parse(body []byte) (fields, error) {
	var in map[string]json.RawMessage
	if json.Unmarshal(body, &in) != nil || in == nil {
		return nil, errSyntax
	}
	out := fields{}
	for k, v := range in {
		k = strings.TrimSpace(k)
		if name := short(k); !strings.Contains(k, "[") {
			k = name
		}
		if _, twice := out[k]; twice {
			return nil, errSyntax
		}
		out[k] = v
	}
	return out, nil
}

type operation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

const (
	add     = "add"
	replace = "replace"
	drop    = "remove"
)

// patch calls set for each change in the body of a PATCH, in their order. An operation without a path has an object, whose
// names are paths.
func patch(body []byte, set func(op, path string, v json.RawMessage) error) error {
	var in struct {
		Operations []operation `json:"Operations"`
	}
	if json.Unmarshal(body, &in) != nil || len(in.Operations) == 0 {
		return errSyntax
	}
	for _, o := range in.Operations {
		o.Op, o.Path = strings.ToLower(o.Op), strings.TrimSpace(o.Path)
		if o.Op != add && o.Op != replace && o.Op != drop {
			return invalid("invalidSyntax", "op must be add, replace, or remove.")
		}
		if o.Path != "" {
			if err := set(o.Op, o.Path, o.Value); err != nil {
				return err
			}
			continue
		}
		if o.Op == drop {
			return invalid("noTarget", "What should be removed? There is no path.")
		}
		f, err := parse(o.Value)
		if err != nil {
			return err
		}
		for _, path := range f.sorted() {
			if err := set(o.Op, path, f[path]); err != nil {
				return err
			}
		}
	}
	return nil
}
