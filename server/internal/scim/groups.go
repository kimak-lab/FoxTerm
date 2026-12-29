package scim

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"foxterm/server/internal/orgs"
)

func (s *server) showGroup(r request, g orgs.DirectoryGroup) object {
	m := meta("Group", s.address(r.by, "Groups", g.ID))
	m["created"], m["lastModified"] = g.Created.UTC(), g.Changed.UTC()
	members := make([]object, 0, len(g.Members))
	for id, name := range g.Members {
		members = append(members, object{"value": id, "display": name})
	}
	slices.SortFunc(members, func(a, b object) int { return strings.Compare(a["value"].(string), b["value"].(string)) })
	out := object{"schemas": []string{groupSchema}, "id": g.ID, "displayName": g.Name, "members": members, "meta": m}
	if g.External != "" {
		out["externalId"] = g.External
	}
	return only(r, out)
}

// setGroup changes one attribute.
func setGroup(g *orgs.DirectoryGroup, op, path string, v json.RawMessage) (err error) {
	name, where, sub, ok := inside(path)
	if !ok || name == "members" && sub != "" {
		return invalid("invalidPath", "This path makes no sense.")
	}
	switch name {
	case "displayname":
		if op == drop {
			return invalid("mutability", "A group needs a displayName.")
		}
		g.Name, err = text(v)
	case "externalid":
		if op == drop {
			v = nil
		}
		g.External, err = text(v)
	case "members":
		if where != "" { // members[value eq "x"]
			attribute, eq, id, ok := compare(where)
			if !ok || eq != "eq" || attribute != "value" || op != drop {
				return invalid("invalidPath", `Only members[value eq "x"] works here, to remove that one.`)
			}
			delete(g.Members, id)
			return nil
		}
		ids, err := members(v)
		if err != nil {
			return err
		}
		// Entra says who should go in the value. Without one, all of them do.
		if op == replace || op == drop && null(v) {
			clear(g.Members)
		}
		for _, id := range ids {
			if op == drop {
				delete(g.Members, id)
			} else if _, in := g.Members[id]; !in {
				g.Members[id] = ""
			}
		}
	}
	return err
}

// members reads a list of them, or one alone. Groups in groups are not there: Okta and Entra send the people in them.
func members(v json.RawMessage) (ids []string, err error) {
	if null(v) {
		return nil, nil
	}
	type member struct {
		Value string `json:"value"`
	}
	var l []member
	if json.Unmarshal(v, &l) != nil {
		var one member
		if json.Unmarshal(v, &one) != nil {
			return nil, invalid("invalidValue", "members must be a list.")
		}
		l = []member{one}
	}
	for _, m := range l {
		if m.Value == "" || !clean(m.Value) {
			return nil, invalid("invalidValue", "A member needs the ID of a user as its value.")
		}
		ids = append(ids, m.Value)
	}
	return ids, nil
}

func readGroup(body []byte, g *orgs.DirectoryGroup) error {
	f, err := parse(body)
	if err != nil {
		return err
	}
	*g = orgs.DirectoryGroup{ID: g.ID, Members: map[string]string{}}
	for _, name := range f.sorted() {
		if null(f[name]) {
			continue
		}
		if err := setGroup(g, replace, name, f[name]); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) groups(r request) (answer, error) {
	f, start, err := find(r)
	if err != nil {
		return answer{}, err
	}
	_, f.Bare = only(r, object{"members": true})["members"]
	f.Bare = !f.Bare
	l, all, err := s.Orgs.DirectoryGroups(r.Context(), r.by, f)
	if err != nil {
		return answer{}, err
	}
	var page []object
	for _, g := range l {
		page = append(page, s.showGroup(r, g))
	}
	return list(all, start, page), nil
}

func (s *server) group(r request) (answer, error) {
	g, err := s.Orgs.DirectoryGroup(r.Context(), r.by, r.PathValue("id"))
	return answer{status: http.StatusOK, body: s.showGroup(r, g)}, err
}

func (s *server) addGroup(r request) (answer, error) {
	var g orgs.DirectoryGroup
	if err := readGroup(r.body, &g); err != nil {
		return answer{}, err
	}
	g, err := s.Orgs.AddDirectoryGroup(r.Context(), r.by, g)
	return answer{http.StatusCreated, s.showGroup(r, g), s.address(r.by, "Groups", g.ID)}, err
}

func (s *server) putGroup(r request) (answer, error) {
	return s.changeGroup(r, func(g *orgs.DirectoryGroup) error { return readGroup(r.body, g) })
}

func (s *server) patchGroup(r request) (answer, error) {
	a, err := s.changeGroup(r, func(g *orgs.DirectoryGroup) error {
		return patch(r.body, func(op, path string, v json.RawMessage) error { return setGroup(g, op, path, v) })
	})
	// It can have thousands of members, and the directory knows them.
	if r.URL.Query().Get("attributes") == "" {
		a = answer{status: http.StatusNoContent}
	}
	return a, err
}

func (s *server) changeGroup(r request, change func(*orgs.DirectoryGroup) error) (answer, error) {
	g, err := s.Orgs.ChangeDirectoryGroup(r.Context(), r.by, r.PathValue("id"), change)
	return answer{status: http.StatusOK, body: s.showGroup(r, g)}, err
}

func (s *server) deleteGroup(r request) (answer, error) {
	return answer{status: http.StatusNoContent}, s.Orgs.DeleteDirectoryGroup(r.Context(), r.by, r.PathValue("id"))
}
