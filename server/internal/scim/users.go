package scim

import (
	"encoding/json"
	"net/http"
	"strings"

	"foxterm/server/internal/orgs"
)

func (s *server) showUser(r request, u orgs.DirectoryUser) object {
	m := meta("User", s.address(r.by, "Users", u.ID))
	m["created"], m["lastModified"] = u.Created.UTC(), u.Changed.UTC()
	out := object{"schemas": []string{userSchema}, "id": u.ID, "userName": u.UserName, "active": u.Active, "meta": m}
	if u.External != "" {
		out["externalId"] = u.External
	}
	if u.Display != "" {
		out["displayName"] = u.Display
	}
	name := object{}
	if u.Given != "" {
		name["givenName"] = u.Given
	}
	if u.Family != "" {
		name["familyName"] = u.Family
	}
	if len(name) > 0 {
		out["name"] = name
	}
	if u.Email != "" {
		out["emails"] = []object{{"value": u.Email, "type": "work", "primary": true}}
	}
	return only(r, out)
}

// setUser changes one attribute. FoxTerm does not need most of them, such as the job title, and leaves them out: a directory
// sends them together with the ones that matter, so an error would be worse.
func setUser(u *orgs.DirectoryUser, op, path string, v json.RawMessage) (err error) {
	name, where, sub, ok := inside(path)
	if !ok {
		return invalid("invalidPath", "This path makes no sense.")
	}
	if op == drop {
		v = nil
	}
	if where != "" {
		if name == "emails" && (sub == "" || sub == "value") && ours(where) {
			if sub == "" && !null(v) {
				u.Email, err = address(v)
			} else {
				u.Email, err = text(v)
			}
		}
		return err
	}
	switch name {
	case "active":
		u.Active, err = truth(v)
	case "username":
		u.UserName, err = text(v)
	case "externalid":
		u.External, err = text(v)
	case "displayname":
		u.Display, err = text(v)
	case "name.givenname":
		u.Given, err = text(v)
	case "name.familyname":
		u.Family, err = text(v)
	case "name":
		if null(v) {
			u.Given, u.Family = "", ""
			return nil
		}
		f, err := parse(v)
		if err != nil {
			return err
		}
		for _, k := range f.sorted() {
			if k == "givenname" || k == "familyname" {
				if err := setUser(u, op, "name."+k, f[k]); err != nil {
					return err
				}
			}
		}
	case "emails":
		u.Email, err = address(v)
	case "emails.value":
		u.Email, err = text(v)
	}
	return err
}

// ours says whether a filter means the one address that is kept here.
func ours(where string) bool {
	name, op, value, ok := compare(where)
	value = strings.ToLower(value)
	return ok && op == "eq" && (name == "type" && value == "work" || name == "primary" && value == "true")
}

// address picks one of several: the primary one, or the one for work, or the first.
func address(v json.RawMessage) (string, error) {
	if null(v) {
		return "", nil
	}
	type email struct {
		Value   string          `json:"value"`
		Type    string          `json:"type"`
		Primary json.RawMessage `json:"primary"`
	}
	var l []email
	if json.Unmarshal(v, &l) != nil {
		var one email
		if json.Unmarshal(v, &one) != nil {
			return "", invalid("invalidValue", "emails must be a list.")
		}
		l = []email{one}
	}
	out, best := "", 0
	for _, e := range l {
		n := 1
		if primary, err := truth(e.Primary); err == nil && primary {
			n = 3
		} else if strings.EqualFold(e.Type, "work") {
			n = 2
		}
		if e.Value != "" && n > best {
			out, best = e.Value, n
		}
	}
	if !clean(out) {
		return "", invalid("invalidValue", "This is not an email address.")
	}
	return out, nil
}

// readUser takes a whole user, as in POST and PUT. What is not there is empty.
func readUser(body []byte, u *orgs.DirectoryUser) error {
	f, err := parse(body)
	if err != nil {
		return err
	}
	// Whoever is not active stays so if the request does not say it.
	*u = orgs.DirectoryUser{ID: u.ID, Active: u.Active}
	for _, name := range f.sorted() {
		if null(f[name]) {
			continue
		}
		if err := setUser(u, replace, name, f[name]); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) users(r request) (answer, error) {
	f, start, err := find(r)
	if err != nil {
		return answer{}, err
	}
	l, all, err := s.Orgs.DirectoryUsers(r.Context(), r.by, f)
	if err != nil {
		return answer{}, err
	}
	var page []object
	for _, u := range l {
		page = append(page, s.showUser(r, u))
	}
	return list(all, start, page), nil
}

func (s *server) user(r request) (answer, error) {
	u, err := s.Orgs.DirectoryUser(r.Context(), r.by, r.PathValue("id"))
	return answer{status: http.StatusOK, body: s.showUser(r, u)}, err
}

func (s *server) addUser(r request) (answer, error) {
	u := orgs.DirectoryUser{Active: true}
	if err := readUser(r.body, &u); err != nil {
		return answer{}, err
	}
	u, err := s.Orgs.AddDirectoryUser(r.Context(), r.by, u)
	return answer{http.StatusCreated, s.showUser(r, u), s.address(r.by, "Users", u.ID)}, err
}

func (s *server) putUser(r request) (answer, error) {
	return s.changeUser(r, func(u *orgs.DirectoryUser) error { return readUser(r.body, u) })
}

func (s *server) patchUser(r request) (answer, error) {
	return s.changeUser(r, func(u *orgs.DirectoryUser) error {
		return patch(r.body, func(op, path string, v json.RawMessage) error { return setUser(u, op, path, v) })
	})
}

func (s *server) changeUser(r request, change func(*orgs.DirectoryUser) error) (answer, error) {
	u, err := s.Orgs.ChangeDirectoryUser(r.Context(), r.by, r.PathValue("id"), change)
	return answer{status: http.StatusOK, body: s.showUser(r, u)}, err
}

func (s *server) deleteUser(r request) (answer, error) {
	return answer{status: http.StatusNoContent}, s.Orgs.DeleteDirectoryUser(r.Context(), r.by, r.PathValue("id"))
}
