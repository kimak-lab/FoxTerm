package scim

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"foxterm/server/internal/orgs"
)

func TestFilter(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`userName eq "budi@example.com"`:    "userName budi@example.com",
		` USERNAME  Eq  "a\"b" `:            `userName a"b`,
		`externalId eq "1 and 2"`:           "externalId 1 and 2",
		userSchema + `:userName eq "x"`:     "userName x",
		`displayName eq ""`:                 "displayName ",
		`userName eq "x" or active eq true`: "", `userName ne "x"`: "", `userName eq x`: "", `userName eq "x`: "", `userName`: "", `active eq true`: "",
		`emails eq "x"`: "", `userName eq ["x"]`: "", `userName eq "x\u0000"`: "", ``: "", `(userName eq "x")`: "",
	} {
		by, value, err := filter(in)
		if got := by + " " + value; err != nil && want != "" || err == nil && got != want {
			t.Errorf("%s: %q, %v", in, got, err)
		}
	}
}

func change(u orgs.DirectoryUser, body string) (orgs.DirectoryUser, error) {
	err := patch([]byte(body), func(op, path string, v json.RawMessage) error { return setUser(&u, op, path, v) })
	return u, err
}

func TestPatchUser(t *testing.T) {
	t.Parallel()
	old := orgs.DirectoryUser{UserName: "budi", Email: "budi@example.com", Given: "Budi", Family: "S", Active: true}
	with := func(fn func(*orgs.DirectoryUser)) orgs.DirectoryUser { u := old; fn(&u); return u }
	off := with(func(u *orgs.DirectoryUser) { u.Active = false })
	for ops, want := range map[string]orgs.DirectoryUser{
		`{"op": "Replace", "path": "active", "value": "False"}`:                                                                                 off,
		`{"op": "replace", "path": "active", "value": false}`:                                                                                   off,
		`{"op": "Replace", "path": "active", "value": [{"$ref": null, "value": "False"}]}`:                                                      off,
		`{"op": "replace", "value": {"active": false}}`:                                                                                         off,
		`{"op": "replace", "value": {"id": "x", "Active": "false", "title": "Boss"}}`:                                                           off,
		`{"op": "Add", "path": "` + userSchema + `:active", "value": "False"}`:                                                                  off,
		`{"op": "Replace", "path": "active", "value": "False"}, {"op": "Replace", "path": "active", "value": "True"}`:                           old,
		`{"op": "Add", "path": "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department", "value": "x"}`:                          old,
		`{"op": "Add", "path": "addresses[type eq \"work\"].formatted", "value": "x"}`:                                                          old,
		`{"op": "Replace", "path": "emails[type eq \"work\"].value", "value": "b@example.com"}`:                                                 with(func(u *orgs.DirectoryUser) { u.Email = "b@example.com" }),
		`{"op": "Replace", "path": "emails[type eq \"home\"].value", "value": "b@example.com"}`:                                                 old,
		`{"op": "remove", "path": "emails[primary eq true]"}`:                                                                                   with(func(u *orgs.DirectoryUser) { u.Email = "" }),
		`{"op": "Add", "value": {"name.givenName": "B", "emails[type eq \"work\"].value": "c@example.com"}}`:                                    with(func(u *orgs.DirectoryUser) { u.Given, u.Email = "B", "c@example.com" }),
		`{"op": "replace", "path": "name", "value": {"familyName": "T"}}`:                                                                       with(func(u *orgs.DirectoryUser) { u.Family = "T" }),
		`{"op": "replace", "path": "emails", "value": [{"value": "a@x"}, {"value": "b@x", "primary": true}, {"value": "c@x", "type": "work"}]}`: with(func(u *orgs.DirectoryUser) { u.Email = "b@x" }),
	} {
		if got, err := change(old, `{"schemas": ["urn:ietf:params:scim:api:messages:2.0:PatchOp"], "Operations": [`+ops+`]}`); err != nil || got != want {
			t.Errorf("%s:\n%+v, %v", ops, got, err)
		}
	}
	for _, ops := range []string{
		`{"op": "replace", "path": "active", "value": "no"}`, `{"op": "replace", "path": "active", "value": 0}`, `{"op": "replace", "path": "active"}`, `{"op": "replace", "path": "active", "value": null}`,
		`{"op": "remove", "path": "active"}`, `{"op": "move", "path": "active", "value": true}`, `{"op": "remove"}`, `{"op": "replace"}`, `{"op": "replace", "value": "x"}`,
		`{"op": "replace", "value": {"active": false, "Active": true}}`, `{"op": "replace", "path": "emails[type eq", "value": "x"}`, `{"op": "replace", "path": "userName", "value": 5}`, ``,
	} {
		if got, err := change(orgs.DirectoryUser{}, `{"Operations": [`+ops+`]}`); err == nil {
			t.Errorf("%s: %+v", ops, got)
		}
	}
}

// A PUT that does not say whether somebody is active changes nothing about that.
func TestPutKeepsActive(t *testing.T) {
	t.Parallel()
	for _, active := range []bool{true, false} {
		u := orgs.DirectoryUser{Email: "old@example.com", Active: active}
		if err := readUser([]byte(`{"userName": "x@example.com", "password": "secret", "active": null}`), &u); err != nil || u != (orgs.DirectoryUser{UserName: "x@example.com", Active: active}) {
			t.Errorf("%+v, %v", u, err)
		}
	}
}

func TestPatchGroup(t *testing.T) {
	t.Parallel()
	for ops, want := range map[string]string{
		`{"op": "Add", "path": "members", "value": [{"$ref": null, "value": "c"}, {"value": "a"}]}`:                        "Ops a b c",
		`{"op": "add", "path": "members", "value": {"value": "c"}}`:                                                        "Ops a b c",
		`{"op": "add", "value": {"members": [{"value": "c", "display": "x"}]}}`:                                            "Ops a b c",
		`{"op": "Remove", "path": "members", "value": [{"$ref": null, "value": "a"}]}`:                                     "Ops b",
		`{"op": "remove", "path": "members[value eq \"a\"]"}`:                                                              "Ops b",
		`{"op": "remove", "path": "members", "value": []}`:                                                                 "Ops a b",
		`{"op": "remove", "path": "members"}`:                                                                              "Ops",
		`{"op": "replace", "path": "members", "value": [{"value": "c"}]}`:                                                  "Ops c",
		`{"op": "replace", "path": "members", "value": []}`:                                                                "Ops",
		`{"op": "replace", "value": {"id": "x", "displayName": "Team"}}`:                                                   "Team a b",
		`{"op": "Replace", "path": "displayName", "value": "Team"}, {"op": "Remove", "path": "members"}`:                   "Team",
		`{"op": "remove", "path": "members[value eq \"a\"]"}, {"op": "add", "path": "members", "value": [{"value": "a"}]}`: "Ops a b",
	} {
		g := orgs.DirectoryGroup{Name: "Ops", Members: map[string]string{"a": "", "b": ""}}
		err := patch([]byte(`{"Operations": [`+ops+`]}`), func(op, path string, v json.RawMessage) error { return setGroup(&g, op, path, v) })
		if got := strings.Join(append([]string{g.Name}, slices.Sorted(maps.Keys(g.Members))...), " "); err != nil || got != want {
			t.Errorf("%s: %q, %v", ops, got, err)
		}
	}
	for _, ops := range []string{
		`{"op": "add", "path": "members[value eq \"a\"]", "value": {}}`, `{"op": "remove", "path": "members[display eq \"a\"]"}`, `{"op": "remove", "path": "members[value eq \"a\"].value"}`,
		`{"op": "add", "path": "members", "value": ["a"]}`, `{"op": "add", "path": "members", "value": [{}]}`, `{"op": "remove", "path": "displayName"}`, `{"op": "remove", "path": "members[value ne \"a\"]"}`,
	} {
		g := orgs.DirectoryGroup{Members: map[string]string{}}
		if err := patch([]byte(`{"Operations": [`+ops+`]}`), func(op, path string, v json.RawMessage) error { return setGroup(&g, op, path, v) }); err == nil {
			t.Errorf("%s: no error", ops)
		}
	}
}
