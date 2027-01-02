package store

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"foxterm/server/internal/testdb"
)

func TestMain(m *testing.M) { testdb.Main(m) }

// setup has the organizations a and b. rani and ali are in a, budi is in b, and sari is in both. op is the operator.
func setup(t *testing.T) (*Store, *pgx.Conn, string) {
	t.Helper()
	owner, api := testdb.New(t)
	ctx := t.Context()
	if from, to, err := Migrate(ctx, owner, api); err != nil || from != 0 || to != latest() {
		t.Fatal(from, to, err)
	}
	c, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	if _, err := c.Exec(ctx, `
		INSERT INTO persons (id, login, name, email, verified) SELECT p, 'login-' || p, 'Name ' || p, p || '@example.com', true FROM unnest(ARRAY['rani', 'ali', 'budi', 'sari', 'op', 'new']) p;
		INSERT INTO devices (id, person, name, system, token) SELECT 'pc-' || id, id, 'PC', 'linux', 'token-' || id FROM persons;
		INSERT INTO operators (person) VALUES ('op');
		INSERT INTO organizations (id, name, root) VALUES ('a', 'A', 'x'), ('b', 'B', 'x'), ('empty', 'Empty', 'x');
		INSERT INTO members (id, org, person, role) VALUES ('a-rani', 'a', 'rani', 'owner'), ('a-ali', 'a', 'ali', 'member'), ('a-sari', 'a', 'sari', 'member'), ('b-budi', 'b', 'budi', 'owner'), ('b-sari', 'b', 'sari', 'admin');
		INSERT INTO invitations (id, org, email, role, secret, expires) SELECT 'inv-' || o, o, 'new@example.com', 'member', 'secret-' || o, now() + '1 day' FROM unnest(ARRAY['a', 'b']) o;
		INSERT INTO invitations (id, org, email, role, secret, expires) VALUES ('inv-old', 'b', 'new@example.com', 'owner', 'secret-old', now() - '1 day'::interval);
		INSERT INTO hosts VALUES ('a', 'pc-rani', 'a-rani', '{10.0.0.1}', 1), ('b', 'pc-budi', 'b-budi', '{10.0.0.2}', 1), ('b', 'pc-sari', 'b-sari', '{10.0.0.3}', 1);
		INSERT INTO shares VALUES ('a', 'pc-rani', 'a-ali', 'to-ali'), ('a', 'pc-rani', 'a-sari', 'to-sari'), ('b', 'pc-budi', 'b-sari', 'b-to-sari');
		INSERT INTO groups VALUES ('a', 'g-a', 'Ops'), ('b', 'g-b', 'Ops');
		INSERT INTO group_members VALUES ('a', 'g-a', 'a-ali'), ('b', 'g-b', 'b-sari');
		INSERT INTO group_shares VALUES ('a', 'pc-rani', 'g-a', 'to-g-a'), ('b', 'pc-budi', 'g-b', 'to-g-b');
		INSERT INTO policies VALUES ('a', 'viewer', 7, true), ('b', '', 0, false);
		INSERT INTO log (org, id, event, result, people) VALUES ('a', 1, 'by-rani', 'ok', '{rani}'), ('a', 2, 'by-ali', 'ok', '{ali}'), ('b', 1, 'by-budi', 'ok', '{budi}'), ('b', 2, 'by-sari', 'ok', '{sari}');
		UPDATE organizations SET logged = 2;
		INSERT INTO revoked VALUES ('a', 'member', 'gone-a', 1, now()), ('b', 'member', 'gone-b', 1, now());
		INSERT INTO directories (org, token, maker) VALUES ('a', 'dir-a', 'rani'), ('b', 'dir-b', 'budi');
		INSERT INTO groups VALUES ('a', 'd-a', 'From there'), ('b', 'd-b', 'From there');
		INSERT INTO directory_groups (org, id) VALUES ('a', 'd-a'), ('b', 'd-b');
		INSERT INTO directory_users (org, id, user_name, address, active, member) VALUES ('a', 'u-ali', 'ali', 'ali@example.com', true, 'a-ali'), ('a', 'u-new', 'new', 'new@example.com', true, NULL), ('b', 'u-budi', 'budi', 'budi@example.com', true, NULL);
		INSERT INTO directory_group_members VALUES ('a', 'd-a', 'u-new'), ('b', 'd-b', 'u-budi');
		INSERT INTO wiki_pages (org, id, place, title, body, change, revision) SELECT o, 'w-' || o, 1, 'Of ' || o, 'Text', 1, 2 FROM unnest(ARRAY['a', 'b']) o;
		INSERT INTO wiki_pages (org, id, parent, place, title, body, change, deleted, deleted_with) VALUES ('a', 'w-old', 'w-a', 1, 'Old', '', 2, now() - '29 days'::interval, 'w-old');
		INSERT INTO wiki_revisions (org, page, number, person, editor, title, body, size) SELECT o, 'w-' || o, n, 'sari', 'Name sari', 'Of ' || o, 'Text', 200 FROM unnest(ARRAY['a', 'b']) o, generate_series(1, 2) n;
		UPDATE organizations SET wiki = 2, wiki_size = 400;
		INSERT INTO boards (org, id, key, name, next, change) SELECT o, 'bd-' || o, 'SHOP', 'Shop', 3, 1 FROM unnest(ARRAY['a', 'b']) o;
		INSERT INTO board_columns (org, board, id, name, kind, place) SELECT o, 'bd-' || o, k || '-' || o, k, k, 0 FROM unnest(ARRAY['a', 'b']) o, unnest(ARRAY['todo', 'done']) k;
		INSERT INTO board_labels (org, board, id, name, color) SELECT o, 'bd-' || o, 'lb-' || o, 'Payment', 'red' FROM unnest(ARRAY['a', 'b']) o;
		INSERT INTO issues (org, id, board, number, kind, title, body, col, priority, labels, place, change) SELECT o, 'is-' || o, 'bd-' || o, 1, 'task', 'Of ' || o, 'Text', 'todo-' || o, 'medium', ARRAY['lb-' || o], 1, 2 FROM unnest(ARRAY['a', 'b']) o;
		INSERT INTO issues (org, id, board, number, kind, title, body, col, priority, place, change, deleted) VALUES ('a', 'is-old', 'bd-a', 2, 'task', 'Old', '', 'todo-a', 'medium', 2, 3, now() - '29 days'::interval);
		INSERT INTO issue_comments (org, id, issue, person, author, body, change) SELECT o, 'co-' || o, 'is-' || o, 'sari', 'Name sari', 'Comment', 4 FROM unnest(ARRAY['a', 'b']) o;
		INSERT INTO issue_images (org, id, board, issue, name, type, width, height, person, change, data) SELECT o, 'im-' || o, 'bd-' || o, 'is-' || o, 'x', 'image/png', 1, 1, 'sari', 5, '\x00ff0a5c' FROM unnest(ARRAY['a', 'b']) o;
		INSERT INTO issue_images (org, id, board, name, type, width, height, person, data) VALUES ('a', 'im-new', 'bd-a', 'x', 'image/png', 1, 1, 'sari', '\x00');
		INSERT INTO issue_events (org, issue, number, person, name, part, size) SELECT o, 'is-' || o, 1, 'sari', 'Name sari', 'created', 200 FROM unnest(ARRAY['a', 'b']) o;
		UPDATE organizations SET board = 5, board_size = 812;
		INSERT INTO bot_owners (person, change, size) SELECT p, 3, 100 FROM unnest(ARRAY['rani', 'budi']) p;
		INSERT INTO bots (person, id, body, change) SELECT p, 'bot-' || p, '{}', 1 FROM unnest(ARRAY['rani', 'budi']) p;
		INSERT INTO bot_chats (person, id, bot, body, device, busy, change) SELECT p, 'chat-' || p, 'bot-' || p, '{}', 'pc-' || p, true, 2 FROM unnest(ARRAY['rani', 'budi']) p;
		INSERT INTO bot_items (person, chat, id, body, device, change) SELECT p, 'chat-' || p, 1, '{"text":"\\u0000"}', 'pc-' || p, 3 FROM unnest(ARRAY['rani', 'budi']) p`); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, api+"&pool_max_conns=2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, c, api
}

func (s *Store) texts(ctx context.Context, scope Scope, q string) (out []string, err error) {
	err = s.In(ctx, scope, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	slices.Sort(out)
	return out, err
}

// What each scope sees when a query has no condition at all.
func TestSees(t *testing.T) {
	s, _, _ := setup(t)
	all := map[string]string{"persons": "id", "devices": "id", "operators": "person", "organizations": "id", "members": "id", "invitations": "id", "revoked": "id", "hosts": "device", "shares": "project",
		"groups": "id", "group_members": "member", "group_shares": "project", "policies": "org", "log": "event",
		"directories": "org", "directory_users": "id", "directory_groups": "id", "directory_group_members": "user_id", "wiki_pages": "id", "wiki_revisions": "page",
		"boards": "id", "board_columns": "id", "board_labels": "id", "issues": "id", "issue_comments": "id", "issue_images": "id", "issue_events": "issue",
		"bot_owners": "person", "bots": "id", "bot_chats": "id", "bot_items": "chat"}
	for _, c := range []struct {
		name  string
		scope Scope
		sees  map[string]string
	}{
		{"nobody", Scope{}, nil},
		{"only an organization", Scope{Org: "a"}, nil},
		{"rani", Scope{Person: "rani"}, map[string]string{"bot_owners": "rani", "bots": "bot-rani", "bot_chats": "chat-rani", "bot_items": "chat-rani", "persons": "rani", "devices": "pc-rani", "organizations": "a", "members": "a-rani", "revoked": "gone-a", "hosts": "pc-rani", "shares": "to-ali to-sari", "groups": "d-a g-a", "group_members": "a-ali", "group_shares": "to-g-a", "policies": "a", "directory_groups": "d-a"}},
		{"ali in a", Scope{Person: "ali", Org: "a"}, map[string]string{"wiki_pages": "w-a w-old", "wiki_revisions": "w-a w-a", "boards": "bd-a", "board_columns": "done-a todo-a", "board_labels": "lb-a", "issues": "is-a is-old", "issue_comments": "co-a", "issue_images": "im-a im-new", "issue_events": "is-a", "persons": "ali rani sari", "devices": "pc-ali pc-rani pc-sari", "organizations": "a", "members": "a-ali a-rani a-sari", "invitations": "inv-a", "revoked": "gone-a", "hosts": "pc-rani", "shares": "to-ali", "groups": "d-a g-a", "group_members": "a-ali", "group_shares": "to-g-a", "policies": "a", "log": "by-ali", "directory_groups": "d-a"}},
		{"rani in a", Scope{Person: "rani", Org: "a"}, map[string]string{"bot_owners": "rani", "bots": "bot-rani", "bot_chats": "chat-rani", "bot_items": "chat-rani", "wiki_pages": "w-a w-old", "wiki_revisions": "w-a w-a", "boards": "bd-a", "board_columns": "done-a todo-a", "board_labels": "lb-a", "issues": "is-a is-old", "issue_comments": "co-a", "issue_images": "im-a im-new", "issue_events": "is-a", "persons": "ali rani sari", "devices": "pc-ali pc-rani pc-sari", "organizations": "a", "members": "a-ali a-rani a-sari", "invitations": "inv-a", "revoked": "gone-a", "hosts": "pc-rani", "shares": "to-ali to-sari", "groups": "d-a g-a", "group_members": "a-ali", "group_shares": "to-g-a", "policies": "a", "log": "by-ali by-rani", "directory_groups": "d-a", "directories": "a", "directory_users": "u-ali u-new"}},
		{"rani tries b", Scope{Person: "rani", Org: "b"}, map[string]string{"bot_owners": "rani", "bots": "bot-rani", "bot_chats": "chat-rani", "bot_items": "chat-rani", "persons": "rani", "devices": "pc-rani", "organizations": "a", "members": "a-rani", "revoked": "gone-a", "hosts": "pc-rani", "shares": "to-ali to-sari", "groups": "d-a g-a", "group_members": "a-ali", "group_shares": "to-g-a", "policies": "a", "directory_groups": "d-a"}},
		{"sari in a", Scope{Person: "sari", Org: "a"}, map[string]string{"wiki_pages": "w-a w-old", "wiki_revisions": "w-a w-a", "boards": "bd-a", "board_columns": "done-a todo-a", "board_labels": "lb-a", "issues": "is-a is-old", "issue_comments": "co-a", "issue_images": "im-a im-new", "issue_events": "is-a", "persons": "ali rani sari", "devices": "pc-ali pc-rani pc-sari", "organizations": "a b", "members": "a-ali a-rani a-sari b-sari", "invitations": "inv-a", "revoked": "gone-a gone-b", "hosts": "pc-budi pc-rani pc-sari", "shares": "b-to-sari to-sari", "groups": "d-a d-b g-a g-b", "group_members": "a-ali b-sari", "group_shares": "to-g-b", "policies": "a b", "directory_groups": "d-a d-b"}},
		{"sari in b", Scope{Person: "sari", Org: "b"}, map[string]string{"wiki_pages": "w-b", "wiki_revisions": "w-b w-b", "boards": "bd-b", "board_columns": "done-b todo-b", "board_labels": "lb-b", "issues": "is-b", "issue_comments": "co-b", "issue_images": "im-b", "issue_events": "is-b", "persons": "budi sari", "devices": "pc-budi pc-sari", "organizations": "a b", "members": "a-sari b-budi b-sari", "invitations": "inv-b inv-old", "revoked": "gone-a gone-b", "hosts": "pc-budi pc-rani pc-sari", "shares": "b-to-sari to-sari", "groups": "d-a d-b g-a g-b", "group_members": "a-ali b-sari", "group_shares": "to-g-b", "policies": "a b", "log": "by-budi by-sari", "directory_groups": "d-a d-b", "directory_users": "u-budi"}},
		{"directory", Scope{Org: "a", Directory: "dir-a"}, map[string]string{"persons": "ali rani sari", "organizations": "a", "members": "a-ali a-rani a-sari", "invitations": "inv-a", "revoked": "gone-a", "groups": "d-a", "group_members": "a-ali",
			"directories": "a", "directory_users": "u-ali u-new", "directory_groups": "d-a", "directory_group_members": "u-new"}},
		{"directory tries b", Scope{Org: "b", Directory: "dir-a"}, nil},
		{"operator", Scope{Person: "op"}, map[string]string{"persons": "op", "devices": "pc-op", "operators": "op", "organizations": "a b empty"}},
		{"operator tries a", Scope{Person: "op", Org: "a"}, map[string]string{"persons": "op", "devices": "pc-op", "operators": "op", "organizations": "a b empty"}},
		{"token", Scope{Token: "token-rani"}, map[string]string{"devices": "pc-rani"}},
		{"sign in", Scope{Login: "login-budi"}, map[string]string{"persons": "budi"}},
		{"invitation", Scope{Person: "new", Invitation: "secret-a"}, map[string]string{"persons": "new", "devices": "pc-new", "organizations": "a", "invitations": "inv-a"}},
		{"old invitation", Scope{Person: "new", Invitation: "secret-old"}, map[string]string{"persons": "new", "devices": "pc-new", "invitations": "inv-old"}},
	} {
		for table, col := range all {
			got, err := s.texts(t.Context(), c.scope, "SELECT "+col+" FROM "+table)
			if err != nil || strings.Join(got, " ") != c.sees[table] {
				t.Errorf("%s sees in %s: %q instead of %q, %v", c.name, table, got, c.sees[table], err)
			}
		}
	}
	if _, err := s.texts(t.Context(), Scope{Person: "op"}, "SELECT code FROM claim"); !Is(err, Denied) {
		t.Error("the API reads the code for the first operator:", err)
	}
}

// What each scope cannot change, although the statement asks for it.
func TestCannotChange(t *testing.T) {
	s, owner, _ := setup(t)
	ctx := t.Context()
	rani, op := Scope{Person: "rani", Org: "a"}, Scope{Person: "op", Org: "a"}
	directory := Scope{Org: "a", Directory: "dir-a"}
	if _, err := owner.Exec(ctx, "INSERT INTO persons (id, login, name, email, verified) VALUES ('vague', 'vague', 'Vague', 'new@example.com', false)"); err != nil {
		t.Fatal(err)
	}
	ownA := `INSERT INTO members (id, org, person, role) VALUES ('x', 'b', 'rani', 'owner')`
	for name, c := range map[string]struct {
		scope Scope
		q     string
	}{
		"join b":                           {rani, ownA},
		"join b while claiming to be in b": {Scope{Person: "rani", Org: "b"}, ownA},
		"move a member to b":               {rani, `UPDATE members SET org = 'b' WHERE id = 'a-ali'`},
		"change a member of b":             {rani, `UPDATE members SET role = 'member' WHERE org = 'b'`},
		"remove a member of b":             {rani, `DELETE FROM members WHERE org = 'b'`},
		"invite to b":                      {rani, `INSERT INTO invitations (id, org, email, role, secret, expires) VALUES ('x', 'b', 'x', 'member', 'x', now())`},
		"cancel an invitation of b":        {rani, `DELETE FROM invitations WHERE org = 'b'`},
		"delete b":                         {rani, `DELETE FROM organizations WHERE id = 'b'`},
		"make an organization":             {rani, `INSERT INTO organizations (id, name, root) VALUES ('x', 'x', 'x')`},
		"new key of a":                     {rani, `UPDATE organizations SET root = 'evil' WHERE id = 'a'`},
		"older epoch":                      {rani, `UPDATE organizations SET epoch = 0 WHERE id = 'a'`},
		"list of b":                        {rani, `UPDATE organizations SET number = 99 WHERE id = 'b'`},
		"revoke in b":                      {rani, `INSERT INTO revoked VALUES ('b', 'member', 'b-budi', 1, now())`},
		"forget a revocation of b":         {rani, `DELETE FROM revoked WHERE org = 'b'`},
		"be the host of another":           {rani, `INSERT INTO hosts VALUES ('a', 'pc-ali', 'a-rani', '{}', 1)`},
		"be a host as another":             {rani, `INSERT INTO hosts VALUES ('a', 'pc-rani', 'a-ali', '{}', 1) ON CONFLICT DO NOTHING`},
		"be a host in b":                   {rani, `INSERT INTO hosts VALUES ('b', 'pc-rani', 'b-budi', '{}', 1)`},
		"move the host of another":         {Scope{Person: "ali", Org: "a"}, `UPDATE hosts SET addresses = '{6.6.6.6}'`},
		"share for another":                {Scope{Person: "ali", Org: "a"}, `INSERT INTO shares VALUES ('a', 'pc-rani', 'a-ali', 'p9')`},
		"take what another shares":         {Scope{Person: "ali", Org: "a"}, `DELETE FROM shares`},
		"group in b":                       {rani, `INSERT INTO groups VALUES ('b', 'x', 'x')`},
		"rename a group of b":              {rani, `UPDATE groups SET name = 'x' WHERE org = 'b'`},
		"delete a group of b":              {rani, `DELETE FROM groups WHERE org = 'b'`},
		"join a group of b":                {rani, `INSERT INTO group_members VALUES ('b', 'g-b', 'b-budi')`},
		"empty a group of b":               {rani, `DELETE FROM group_members WHERE org = 'b'`},
		"share with a group for another":   {Scope{Person: "ali", Org: "a"}, `INSERT INTO group_shares VALUES ('a', 'pc-rani', 'g-a', 'p9')`},
		"policy of b":                      {rani, `UPDATE policies SET max_days = 1 WHERE org = 'b'`},
		"new policy of b":                  {rani, `INSERT INTO policies VALUES ('b', '', 0, false) ON CONFLICT DO NOTHING`},
		"write into the log":               {rani, `INSERT INTO log (org, id, event, result) VALUES ('a', 9, 'x', 'x')`},
		"change the log":                   {rani, `UPDATE log SET event = 'x'`},
		"forget the log":                   {rani, `DELETE FROM log`},
		"write into the log of b":          {rani, `SELECT write_log('b', 'pc-rani', '{"event": "x", "result": "x", "subject": "", "role": ""}')`},
		"operator writes into the log":     {op, `SELECT write_log('a', 'pc-op', '{"event": "member-join", "result": "x", "subject": "", "role": ""}')`},
		"nobody writes into the log":       {Scope{Org: "a"}, `SELECT write_log('a', 'pc-rani', '{"event": "x", "result": "x", "subject": "", "role": ""}')`},
		"tell something as another host":   {rani, `SELECT write_host_log('a', 'pc-ali', '[]', 9)`},
		"tell b something":                 {rani, `SELECT write_host_log('b', 'pc-rani', '[]', 9)`},
		"new statement of a":               {rani, `UPDATE organizations SET statement = 'evil' WHERE id = 'a'`},
		"become an operator":               {rani, `INSERT INTO operators (person) VALUES ('rani')`},
		"device of another":                {rani, `UPDATE devices SET token = 'mine' WHERE person = 'ali'`},
		"device for another":               {rani, `INSERT INTO devices (id, person, name, system) VALUES ('x', 'ali', 'x', 'x')`},
		"name of another":                  {rani, `UPDATE persons SET name = 'x' WHERE id = 'ali'`},
		"own login":                        {rani, `UPDATE persons SET login = 'login-budi' WHERE id = 'rani'`},
		"operator joins a":                 {op, `INSERT INTO members (id, org, person, role) VALUES ('x', 'a', 'op', 'owner')`},
		"operator invites to a":            {op, `INSERT INTO invitations (id, org, email, role, secret, expires) VALUES ('x', 'a', 'x', 'owner', 'x', now())`},
		"operator deletes a":               {op, `DELETE FROM organizations WHERE id = 'a'`},
		"operator as a member":             {Scope{Person: "op", Org: "empty"}, `INSERT INTO invitations (id, org, email, role, secret, expires) VALUES ('x', 'empty', 'x', 'member', 'x', now())`},
		"higher role than invited":         {Scope{Person: "new", Invitation: "secret-a"}, `INSERT INTO members (id, org, person, role) VALUES ('x', 'a', 'new', 'owner')`},
		"another person than invited":      {Scope{Person: "new", Invitation: "secret-a"}, `INSERT INTO members (id, org, person, role) VALUES ('x', 'a', 'budi', 'member')`},
		"other organization than invited":  {Scope{Person: "new", Invitation: "secret-a"}, `INSERT INTO members (id, org, person, role) VALUES ('x', 'b', 'new', 'member')`},
		"old invitation":                   {Scope{Person: "new", Invitation: "secret-old"}, `INSERT INTO members (id, org, person, role) VALUES ('x', 'b', 'new', 'owner')`},
		"make another wait":                {Scope{Person: "new", Invitation: "secret-a"}, `UPDATE invitations SET waiting = 'budi'`},
		"directory of b":                   {rani, `UPDATE directories SET token = 'mine' WHERE org = 'b'`},
		"turn on the directory of b":       {rani, `INSERT INTO directories (org, token) VALUES ('b', 'mine') ON CONFLICT DO NOTHING`},
		"a member turns it off":            {Scope{Person: "ali", Org: "a"}, `DELETE FROM directories`},
		"a member takes the token":         {Scope{Person: "ali", Org: "a"}, `UPDATE directories SET token = 'mine'`},
		"a member may be anybody":          {Scope{Person: "ali", Org: "a"}, `UPDATE directory_users SET address = 'x'`},
		"say who somebody is":              {directory, `UPDATE directory_users SET member = 'a-rani' WHERE id = 'u-new'`},
		"directory adds a member":          {directory, `INSERT INTO members (id, org, person, role) VALUES ('x', 'a', 'new', 'member')`},
		"directory makes an Admin":         {directory, `UPDATE members SET role = 'admin' WHERE id = 'a-ali'`},
		"directory changes an Owner":       {directory, `UPDATE members SET role = 'member' WHERE id = 'a-rani'`},
		"directory removes an Owner":       {directory, `DELETE FROM members WHERE role = 'owner'`},
		"directory removes a member of b":  {directory, `DELETE FROM members WHERE org = 'b'`},
		"directory deletes a":              {directory, `DELETE FROM organizations`},
		"directory invites":                {directory, `INSERT INTO invitations (id, org, email, role, secret, expires) VALUES ('x', 'a', 'x', 'owner', 'x', now())`},
		"directory makes a new token":      {directory, `UPDATE directories SET token = 'mine'`},
		"directory changes other groups":   {directory, `UPDATE groups SET name = 'x' WHERE id <> 'd-a'`},
		"directory deletes other groups":   {directory, `DELETE FROM groups WHERE id <> 'd-a'`},
		"directory joins other groups":     {directory, `INSERT INTO group_members VALUES ('a', 'g-a', 'a-rani')`},
		"directory empties other groups":   {directory, `DELETE FROM group_members WHERE group_id = 'g-a'`},
		"directory changes the policy":     {directory, `UPDATE policies SET max_days = 1`},
		"directory adds a user to b":       {directory, `INSERT INTO directory_users (org, id, user_name, address, active) VALUES ('b', 'x', 'x', 'x', true)`},
		"directory writes as a person":     {directory, `SELECT write_log('a', '', '{"event": "x", "result": "x", "subject": "", "role": ""}')`},
		"directory writes into the log b":  {Scope{Org: "b", Directory: "dir-a"}, `SELECT write_directory_log('b', '{"event": "x", "result": "x", "subject": "", "role": ""}', false)`},
		"a person writes as a directory":   {rani, `SELECT write_directory_log('a', '{"event": "x", "result": "x", "subject": "", "role": ""}', false)`},
		"connect somebody in b":            {rani, `SELECT connect_directory('b', 'u-budi', NULL, true, false)`},
		"join as an Admin":                 {Scope{Person: "new", Org: "a"}, `INSERT INTO members (id, org, person, role) VALUES ('x', 'a', 'new', 'admin')`},
		"join without a verified address":  {Scope{Person: "vague", Org: "a"}, `INSERT INTO members (id, org, person, role) VALUES ('x', 'a', 'vague', 'member')`},
		"join for another":                 {Scope{Person: "op", Org: "a"}, `INSERT INTO members (id, org, person, role) VALUES ('x', 'a', 'new', 'member')`},
		"page in b":                        {rani, `INSERT INTO wiki_pages (org, id, place, title, body, change) VALUES ('b', 'x', 1, 'x', 'x', 9)`},
		"page of b":                        {rani, `UPDATE wiki_pages SET body = 'x' WHERE org = 'b'`},
		"page into b":                      {rani, `UPDATE wiki_pages SET org = 'b' WHERE org = 'a'`},
		"write in b":                       {rani, `SELECT write_wiki('b', 'w-b', '')`},
		"write as another":                 {rani, `INSERT INTO wiki_revisions (org, page, number, person, editor, title, body, size) VALUES ('a', 'w-a', 9, 'ali', 'x', 'x', 'x', 0)`},
		"change what somebody wrote":       {rani, `UPDATE wiki_revisions SET body = 'x'`},
		"name of who wrote a page":         {rani, `UPDATE wiki_pages SET editor = 'x'`},
		"forget a revision":                {rani, `DELETE FROM wiki_revisions`},
		"forget a page":                    {rani, `DELETE FROM wiki_pages`},
		"a member wipes a revision":        {Scope{Person: "ali", Org: "a"}, `SELECT wipe_wiki_revision('a', 'w-a', 1)`},
		"an Owner wipes one of b":          {rani, `SELECT wipe_wiki_revision('b', 'w-b', 1)`},
		"a wiki without a limit":           {rani, `UPDATE organizations SET wiki_size = 0`},
		"directory reads or writes a wiki": {directory, `UPDATE wiki_pages SET body = 'x'`},
		"operator writes a wiki":           {op, `UPDATE wiki_pages SET body = 'x'`},
		"a member makes a board":           {Scope{Person: "ali", Org: "a"}, `INSERT INTO boards (org, id, key, name, change) VALUES ('a', 'x', 'X', 'x', 9)`},
		"board in b":                       {rani, `INSERT INTO boards (org, id, key, name, change) VALUES ('b', 'x', 'X', 'x', 9)`},
		"another key":                      {rani, `UPDATE boards SET key = 'X'`},
		"column in b":                      {rani, `UPDATE board_columns SET name = 'x' WHERE org = 'b'`},
		"column into b":                    {rani, `UPDATE board_columns SET org = 'b', board = 'bd-b' WHERE id = 'done-a'`},
		"label of b":                       {rani, `DELETE FROM board_labels WHERE org = 'b'`},
		"issue in b":                       {rani, `INSERT INTO issues (org, id, board, number, kind, title, body, col, priority, place, change) VALUES ('b', 'x', 'bd-b', 9, 'task', 'x', 'x', 'todo-b', 'low', 1, 9)`},
		"issue of b":                       {rani, `UPDATE issues SET body = 'x' WHERE org = 'b'`},
		"another number":                   {rani, `UPDATE issues SET number = 9`},
		"name of who wrote an issue":       {rani, `UPDATE issues SET editor = 'x'`},
		"forget an issue":                  {rani, `DELETE FROM issues`},
		"write an issue in b":              {rani, `SELECT write_issue('b', 'is-b', '', 'text', '', '', '', '', '')`},
		"change what was done":             {rani, `UPDATE issue_events SET name = 'x'`},
		"forget what was done":             {rani, `DELETE FROM issue_events`},
		"comment as another":               {rani, `INSERT INTO issue_comments (org, id, issue, person, author, body, change) VALUES ('a', 'x', 'is-a', 'ali', 'x', 'x', 9)`},
		"comment in b":                     {rani, `SELECT write_comment('b', 'is-b', 'x', '', 'x')`},
		"change a comment without asking":  {rani, `UPDATE issue_comments SET body = 'x'`},
		"image in b":                       {rani, `SELECT add_image('b', 'bd-b', 'x', 'x', 'image/png', 1, 1, 'x')`},
		"change an image":                  {rani, `UPDATE issue_images SET data = 'x'`},
		"drop an image without asking":     {rani, `SELECT drop_images('a', '{im-a}')`},
		"a member wipes an image":          {Scope{Person: "ali", Org: "a"}, `SELECT wipe_image('a', 'im-a')`},
		"an Owner wipes an image of b":     {rani, `SELECT wipe_image('b', 'im-b')`},
		"a member wipes a board":           {Scope{Person: "ali", Org: "a"}, `SELECT wipe_board('a', 'bd-a')`},
		"an Owner wipes a board of b":      {rani, `SELECT wipe_board('b', 'bd-b')`},
		"a member empties a column":        {Scope{Person: "ali", Org: "a"}, `SELECT empty_column('a', 'bd-a', 'todo-a', 'done-a')`},
		"boards without a limit":           {rani, `UPDATE organizations SET board_size = 0`},
		"directory writes an issue":        {directory, `UPDATE issues SET body = 'x'`},
		"operator writes an issue":         {op, `UPDATE issues SET body = 'x'`},
		"bot of another":                   {Scope{Person: "ali", Org: "a"}, `UPDATE bots SET body = 'x'`},
		"chat of another":                  {Scope{Person: "ali", Org: "a"}, `UPDATE bot_chats SET device = 'pc-ali'`},
		"message in a chat of another":     {Scope{Person: "ali", Org: "a"}, `INSERT INTO bot_items (person, chat, id, body, device, change) VALUES ('rani', 'chat-rani', 2, '{}', 'pc-ali', 9)`},
		"delete what another has said":     {op, `DELETE FROM bot_items`},
		"bot for another":                  {rani, `UPDATE bots SET person = 'budi'`},
		"bots without an owner":            {rani, `INSERT INTO bot_owners (person) VALUES ('ali')`},
		"turn the rules off":               {rani, `ALTER TABLE members DISABLE ROW LEVEL SECURITY`},
		"other rules":                      {rani, `CREATE POLICY x ON members USING (true)`},
		"own function":                     {rani, `CREATE OR REPLACE FUNCTION my_orgs() RETURNS SETOF text LANGUAGE sql AS 'SELECT ''b'''`},
		"empty a table":                    {rani, `TRUNCATE members CASCADE`},
		"other version":                    {rani, `DELETE FROM schema_version`},
	} {
		n := int64(-1)
		err := s.In(ctx, c.scope, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, c.q)
			n = tag.RowsAffected()
			return err
		})
		if err == nil && n != 0 {
			t.Errorf("%s: changed %d rows", name, n)
		}
		if err != nil && !Is(err, Denied) {
			t.Errorf("%s: refused for another reason: %v", name, err)
		}
	}
	var n int
	if err := owner.QueryRow(ctx, "SELECT count(*) FROM members").Scan(&n); err != nil || n != 5 {
		t.Error("members:", n, err)
	}
}

func TestClaim(t *testing.T) {
	s, _, _ := setup(t)
	ctx := t.Context()
	call := func(scope Scope, q string) (ok bool) {
		t.Helper()
		if err := s.In(ctx, scope, func(tx pgx.Tx) error { return tx.QueryRow(ctx, q).Scan(&ok) }); err != nil {
			t.Error(q, err)
		}
		return ok
	}
	if call(Scope{Person: "new"}, "SELECT claim_operator('')") || call(Scope{Person: "new"}, "SELECT claim_operator(NULL)") {
		t.Error("claimed before there is a code")
	}
	if !call(Scope{}, "SELECT claimable()") || !call(Scope{}, "SELECT set_claim_code('hash')") {
		t.Error("no code")
	}
	if call(Scope{Person: "new"}, "SELECT claim_operator('guess')") || call(Scope{}, "SELECT claim_operator('hash')") {
		t.Error("claimed without the code or without signing in")
	}
	var won int
	var mu sync.Mutex
	var all sync.WaitGroup
	for _, p := range []string{"new", "rani", "ali", "budi"} {
		all.Go(func() {
			if call(Scope{Person: p}, "SELECT claim_operator('hash')") {
				mu.Lock()
				won++
				mu.Unlock()
			}
		})
	}
	all.Wait()
	if won != 1 {
		t.Errorf("%d people have claimed it", won)
	}
	if call(Scope{}, "SELECT claimable()") || call(Scope{}, "SELECT set_claim_code('again')") || call(Scope{Person: "rani"}, "SELECT claim_operator('again')") {
		t.Error("claimed twice")
	}
}

// Requests of both organizations take turns on two connections, and some of them fail.
func TestTurns(t *testing.T) {
	s, _, _ := setup(t)
	ctx := t.Context()
	stop := errors.New("stop")
	want := map[string]string{"rani": "a-ali a-rani a-sari", "budi": "b-budi b-sari", "": ""}
	var all sync.WaitGroup
	for range 60 {
		all.Go(func() {
			for range 10 {
				who := []string{"rani", "budi", ""}[rand.IntN(3)]
				org := map[string]string{"rani": "a", "budi": "b"}[who]
				how := rand.IntN(4)
				func() {
					defer func() { _ = recover() }()
					err := s.In(ctx, Scope{Person: who, Org: org}, func(tx pgx.Tx) error {
						rows, err := tx.Query(ctx, "SELECT id FROM members ORDER BY id")
						if err != nil {
							return err
						}
						got, err := pgx.CollectRows(rows, pgx.RowTo[string])
						if err != nil || strings.Join(got, " ") != want[who] {
							t.Errorf("%q sees %v, %v", who, got, err)
						}
						switch how {
						case 0:
							return stop
						case 1:
							panic("a mistake")
						case 2:
							_, err := tx.Exec(ctx, "SELECT 1/0")
							return err
						}
						return nil
					})
					if how == 3 && err != nil {
						t.Error(err)
					}
				}()
			}
		})
	}
	all.Wait()
	if n := s.pool.Stat().AcquiredConns(); n != 0 {
		t.Errorf("%d connections are still in use", n)
	}
}

func TestRefusesOtherDatabases(t *testing.T) {
	s, owner, api := setup(t)
	ctx := t.Context()
	role := s.pool.Config().ConnConfig.User
	for _, c := range []struct{ do, undo, says string }{
		{"ALTER ROLE %s BYPASSRLS", "ALTER ROLE %s NOBYPASSRLS", "all organizations"},
		{"GRANT postgres TO %s", "REVOKE postgres FROM %s", "all organizations"},
		{"ALTER TABLE members DISABLE ROW LEVEL SECURITY", "ALTER TABLE members ENABLE ROW LEVEL SECURITY", "members"},
		{"CREATE TABLE forgotten (org text); GRANT SELECT ON forgotten TO %s", "DROP TABLE forgotten", "forgotten"},
		{"CREATE VIEW everything AS SELECT * FROM members; GRANT SELECT ON everything TO %s", "DROP VIEW everything", "everything"},
		{"ALTER TABLE revoked OWNER TO %s", "ALTER TABLE revoked OWNER TO postgres", "revoked"},
		{"INSERT INTO schema_version VALUES (999)", "DELETE FROM schema_version WHERE version = 999", "999"},
	} {
		with := func(q string) string {
			if strings.Contains(q, "%s") {
				return fmt.Sprintf(q, role)
			}
			return q
		}
		if _, err := owner.Exec(ctx, with(c.do)); err != nil {
			t.Fatal(c.do, err)
		}
		if x, err := Open(ctx, api); err == nil {
			x.Close()
			t.Errorf("%s: opened", c.do)
		} else if !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.do, err)
		}
		if _, err := owner.Exec(ctx, with(c.undo)); err != nil {
			t.Fatal(c.undo, err)
		}
	}
	if err := s.Check(ctx); err != nil {
		t.Error(err)
	}
	address := owner.Config().ConnString()
	if x, err := Open(ctx, address); err == nil {
		x.Close()
		t.Error("opened as the owner")
	}
	if _, _, err := Migrate(ctx, address, address); err == nil || !strings.Contains(err.Error(), "same role") {
		t.Error(err)
	}
	// Again, and with a new password.
	next := strings.Replace(api, "it%27s", "another", 1)
	if next == api {
		t.Fatal(api)
	}
	if from, to, err := Migrate(ctx, address, next); err != nil || from != to {
		t.Error(from, to, err)
	}
	if x, err := Open(ctx, api); err == nil {
		x.Close()
		t.Error("the old password still works")
	} else if strings.Contains(err.Error(), "test") && strings.Contains(err.Error(), "it's") {
		t.Error("the error has the password:", err)
	}
	if x, err := Open(ctx, next); err != nil {
		t.Error(err)
	} else {
		x.Close()
	}
}

// Only what is in the trash for 30 days goes away by itself, and only an Owner or Admin can wipe the rest.
func TestWikiTrash(t *testing.T) {
	s, owner, _ := setup(t)
	ctx := t.Context()
	number := func(scope Scope, q string) (n int64) {
		t.Helper()
		if err := s.In(ctx, scope, func(tx pgx.Tx) error { return tx.QueryRow(ctx, q).Scan(&n) }); err != nil {
			t.Fatal(q, err)
		}
		return n
	}
	wipe := `SELECT wipe_wiki('a', '{w-a,w-old}')`
	for name, scope := range map[string]Scope{"nobody": {}, "a member": {Person: "ali", Org: "a"}, "somebody in b": {Person: "budi", Org: "b"}, "somebody who says to be in a": {Person: "budi", Org: "a"}} {
		if n := number(scope, wipe); n != 0 {
			t.Errorf("%s has wiped %d pages", name, n)
		}
	}
	if n := number(Scope{}, "SELECT empty_wiki_trash()"); n != 0 {
		t.Error("too early:", n)
	}
	if _, err := owner.Exec(ctx, "UPDATE wiki_pages SET deleted = now() - '31 days'::interval WHERE id = 'w-old'"); err != nil {
		t.Fatal(err)
	}
	if a, b := number(Scope{}, "SELECT empty_wiki_trash()"), number(Scope{}, "SELECT empty_wiki_trash()"); a != 1 || b != 0 {
		t.Error(a, b)
	}
	if got, err := s.texts(ctx, Scope{Person: "ali", Org: "a"}, "SELECT id || ' ' || title || ' ' || gone || ' ' || change FROM wiki_pages ORDER BY id"); err != nil || strings.Join(got, ", ") != "w-a Of a false 1, w-old  true 3" {
		t.Error(got, err)
	}
}

// The same for issues, and images that no text has go away after a day. Nobody can change what another one has said.
func TestBoardTrash(t *testing.T) {
	s, owner, _ := setup(t)
	ctx := t.Context()
	ask := func(scope Scope, q string) (out string) {
		t.Helper()
		if err := s.In(ctx, scope, func(tx pgx.Tx) error { return tx.QueryRow(ctx, "SELECT ("+q+")::text").Scan(&out) }); err != nil {
			t.Fatal(q, err)
		}
		return out
	}
	ali, rani, sari := Scope{Person: "ali", Org: "a"}, Scope{Person: "rani", Org: "a"}, Scope{Person: "sari", Org: "a"}
	for name, scope := range map[string]Scope{"nobody": {}, "a member": ali, "somebody in b": {Person: "budi", Org: "b"}, "somebody who says to be in a": {Person: "budi", Org: "a"}} {
		if n := ask(scope, "SELECT wipe_issues('a', '{is-a,is-old}')"); n != "0" {
			t.Errorf("%s has wiped %s issues", name, n)
		}
	}
	for q, scope := range map[string]Scope{"SELECT edit_comment('a', 'co-a', 'x', '{}')": rani, "SELECT wipe_comment('a', 'co-a')": ali} {
		if got := ask(scope, q); got != "false" {
			t.Error(q, got)
		}
	}
	if a, b := ask(Scope{}, "SELECT empty_board_trash()"), ask(Scope{}, "SELECT forget_images()"); a != "0" || b != "0" {
		t.Error("too early:", a, b)
	}
	if _, err := owner.Exec(ctx, "UPDATE issues SET deleted = now() - '31 days'::interval WHERE id = 'is-old'; UPDATE issue_images SET time = now() - '25 hours'::interval"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1", "0"} {
		if a, b := ask(Scope{}, "SELECT empty_board_trash()"), ask(Scope{}, "SELECT forget_images()"); a != want || b != want {
			t.Error(a, b, "instead of", want)
		}
	}
	// The one in an issue stays, until its issue or comment goes.
	if got := ask(sari, "SELECT string_agg(id, ' ') FROM issue_images"); got != "im-a" {
		t.Error("images:", got)
	}
	if got := ask(ali, "SELECT title || '|' || gone || '|' || change || '|' || number FROM issues WHERE id = 'is-old'"); got != "|true|6|2" {
		t.Error(got)
	}
	// Nothing counts anymore once a board is gone.
	if n := ask(rani, "SELECT wipe_board('a', 'bd-a')"); n != "1" {
		t.Error("wiped", n)
	}
	if got := ask(rani, "SELECT (SELECT count(*) FROM issues) + (SELECT count(*) FROM issue_comments) + (SELECT count(*) FROM issue_images) + (SELECT count(*) FROM issue_events) + (SELECT count(*) FROM board_columns)"); got != "0" {
		t.Error("left:", got)
	}
}
