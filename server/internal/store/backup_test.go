package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/server/internal/testdb"
)

func TestBackup(t *testing.T) {
	_, old, _ := setup(t)
	ctx := t.Context()
	if _, err := old.Exec(ctx, `UPDATE persons SET name = E'Tab\t"quote" \\N é\n' WHERE id = 'rani'; UPDATE organizations SET number = 7, root = '\x00ff0a'; UPDATE claim SET claimed = now();
		INSERT INTO directory_users (org, id, user_name, address, active, gone) VALUES ('a', 'u-out', 'out', 'out@example.com', true, true)`); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Backup(ctx, old.Config().ConnString(), &b); err != nil {
		t.Fatal(err)
	}
	owner, api := testdb.New(t)
	at, err := Restore(ctx, owner, api, bytes.NewReader(b.Bytes()))
	if err != nil || time.Since(at) > time.Minute {
		t.Fatal(at, err)
	}
	next, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close(ctx)
	dump := func(c *pgx.Conn, table, order string) (out string) {
		t.Helper()
		if err := c.QueryRow(ctx, "SELECT coalesce(json_agg(x ORDER BY "+order+"), '[]')::text FROM "+table+" x").Scan(&out); err != nil {
			t.Fatal(table, err)
		}
		return out
	}
	for table, order := range map[string]string{"persons": "id", "devices": "id", "operators": "person", "claim": "one", "revoked": "id",
		"(SELECT id, org, person, role, joined FROM members)": "id", "groups": "org, id", "group_members": "org, member", "policies": "org", "log": "org, id", "wiki_pages": "org, id", "wiki_revisions": "org, page, number",
		"boards": "org, id", "board_columns": "org, id", "board_labels": "org, id", "issues": "org, id", "issue_comments": "org, id", "issue_images": "org, id", "issue_events": "org, issue, number",
		"bots": "person, id", "bot_items": "person, chat, id", "(SELECT person, id, bot, body, change FROM bot_chats)": "person, id"} {
		if a, b := dump(old, table, order), dump(next, table, order); a != b || a == "[]" {
			t.Errorf("%s:\n%s\n%s", table, a, b)
		}
	}
	var good bool
	if err := next.QueryRow(ctx, `SELECT bool_and(review AND confirm = EXISTS (SELECT FROM members m WHERE m.org = organizations.id) AND epoch > 1700000000 AND number = 1 AND logged = 2 AND signed IS NULL AND root = '\x00ff0a') AND count(*) = 3 FROM organizations`).Scan(&good); err != nil || !good {
		t.Error("organizations:", dump(next, "organizations", "id"), err)
	}
	// Certificates from after the backup have a higher generation than the one in it.
	if err := next.QueryRow(ctx, "SELECT bool_and(generation > 1700000000) FROM members").Scan(&good); err != nil || !good {
		t.Error("generations:", err)
	}
	// One that was cancelled after the backup must not come back.
	if err := next.QueryRow(ctx, `SELECT count(*) = 0 FROM invitations i JOIN members m ON m.org = i.org`).Scan(&good); err != nil || !good || dump(old, "invitations", "id") == "[]" {
		t.Error("invitations:", dump(next, "invitations", "id"), err)
	}
	// Nor who the directory of a company lets in, or its token. Who has joined stays connected, and who was removed stays out, until an Owner has looked.
	if err := next.QueryRow(ctx, `SELECT (SELECT bool_and(token IS NULL AND maker IS NULL) AND count(*) = 2 FROM directories) AND (SELECT string_agg(id, ' ' ORDER BY id) FROM directory_users) = 'u-ali u-out'
		AND (SELECT count(*) FROM directory_groups) = 2 AND (SELECT count(*) FROM directory_group_members) = 0`).Scan(&good); err != nil || !good {
		t.Error("directories:", dump(next, "directories", "org"), dump(next, "directory_users", "id"), err)
	}
	// Computers must not go on from what they know of the wiki.
	if a, b := dump(old, "(SELECT id, wiki_tag FROM organizations)", "id"), dump(next, "(SELECT id, wiki_tag FROM organizations)", "id"); a == b {
		t.Error("the wiki has the same tag")
	}
	if a, b := dump(old, "(SELECT id, board_tag FROM organizations)", "id"), dump(next, "(SELECT id, board_tag FROM organizations)", "id"); a == b {
		t.Error("the boards have the same tag")
	}
	// Nor of the bots, and no computer holds a chat until it says so.
	if err := next.QueryRow(ctx, "SELECT (SELECT bool_and(device = '' AND NOT busy) AND count(*) = 2 FROM bot_chats)").Scan(&good); err != nil || !good || dump(old, "bot_owners", "person") == dump(next, "bot_owners", "person") {
		t.Error("bots:", dump(next, "bot_owners", "person"), dump(next, "bot_chats", "id"), err)
	}
	// It works, with the rules.
	s, err := Open(ctx, api)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.texts(ctx, Scope{Person: "rani", Org: "a"}, "SELECT id FROM members"); err != nil || strings.Join(got, " ") != "a-ali a-rani a-sari" {
		t.Error(got, err)
	}
	// It never replaces anything.
	if _, err := Restore(ctx, owner, api, bytes.NewReader(b.Bytes())); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Error(err)
	}
	// Half of a backup leaves nothing behind.
	owner, api = testdb.New(t)
	for name, x := range map[string][]byte{"half": b.Bytes()[:b.Len()/2], "without its end": b.Bytes()[:b.Len()-6], "something else": []byte("x"), "nothing": nil} {
		if _, err := Restore(ctx, owner, api, bytes.NewReader(x)); err == nil {
			t.Errorf("%s: restored", name)
		}
	}
	if _, err := Restore(ctx, owner, api, bytes.NewReader(b.Bytes())); err != nil {
		t.Error("after a backup that was broken:", err)
	}
}

// A backup of a version that had fewer tables.
func TestOlderBackup(t *testing.T) {
	owner, _ := testdb.New(t)
	ctx := t.Context()
	c, err := connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if err := pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE schema_version (version int PRIMARY KEY, at timestamptz NOT NULL DEFAULT now())"); err != nil {
			return err
		}
		if err := upTo(ctx, tx, 0, 3); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO persons (id, login, name, email, verified) VALUES ('rani', 'x', 'Rani', 'rani@example.com', true);
			INSERT INTO organizations (id, name, root) VALUES ('a', 'A', 'x'); INSERT INTO members (id, org, person, role) VALUES ('a-rani', 'a', 'rani', 'owner')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Backup(ctx, owner, &b); err != nil {
		t.Fatal(err)
	}
	next, api := testdb.New(t)
	if _, err := Restore(ctx, next, api, &b); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, api)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.texts(ctx, Scope{Person: "rani"}, "SELECT id FROM members"); err != nil || strings.Join(got, " ") != "a-rani" {
		t.Error(got, err)
	}
}

// A migration that stops in the middle leaves the database as it was.
func TestInterrupted(t *testing.T) {
	owner, api := testdb.New(t)
	ctx := t.Context()
	c, err := connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if err := migrate(ctx, c, api, func(tx pgx.Tx, from int) error {
		if err := upTo(ctx, tx, from, latest()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "SELECT 1/0")
		return err
	}); err == nil {
		t.Fatal("no error")
	}
	var n int
	if err := c.QueryRow(ctx, "SELECT count(*) FROM pg_class WHERE relnamespace = 'public'::regnamespace").Scan(&n); err != nil || n != 0 {
		t.Error(n, "tables are left", err)
	}
	if _, _, err := Migrate(ctx, owner, api); err != nil {
		t.Error(err)
	}
}

// Images are in many parts, so that not all of them are in memory at once.
func TestBackupParts(t *testing.T) {
	_, old, _ := setup(t)
	ctx := t.Context()
	before := partSize
	partSize = 1000
	t.Cleanup(func() { partSize = before })
	if _, err := old.Exec(ctx, `INSERT INTO issue_images (org, id, board, name, type, width, height, person, data) SELECT 'a', 'many-' || n, 'bd-a', E'it\'s \t x', 'image/png', 1, 1, 'sari', decode(repeat(lpad(to_hex(n), 2, '0'), 300), 'hex') FROM generate_series(1, 50) n`); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Backup(ctx, old.Config().ConnString(), &b); err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	n, files := 0, tar.NewReader(z)
	for {
		h, err := files.Next()
		if err != nil {
			break
		}
		if h.Name == "issue_images" {
			if n++; h.Size > 4*int64(partSize) {
				t.Error("a part has", h.Size)
			}
		}
	}
	if n < 10 {
		t.Error(n, "parts")
	}
	owner, api := testdb.New(t)
	if _, err := Restore(ctx, owner, api, bytes.NewReader(b.Bytes())); err != nil {
		t.Fatal(err)
	}
	next, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close(ctx)
	var x, y string
	const all = "SELECT count(*) || md5(string_agg(org || id || name || data::text, '|' ORDER BY org, id)) FROM issue_images"
	if err := errors.Join(old.QueryRow(ctx, all).Scan(&x), next.QueryRow(ctx, all).Scan(&y)); err != nil || x != y {
		t.Error(x, y, err)
	}
}
